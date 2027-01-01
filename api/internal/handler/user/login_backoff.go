package user

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cscan/pkg/response"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"
)

const (
	loginWindow       = 15 * time.Minute
	loginThreshold    = 5
	loginBuckets      = 8192
	loginLease        = 30 * time.Second
	loginStoreTimeout = time.Second
)

type loginBackoff struct {
	store *redis.Client
	keys  []string
}

type loginAttempt struct {
	bucket, id string
}

func newLoginBackoff(client *redis.Client, database string) loginBackoff {
	// Processes serving one database must share the same counters. Keep both
	// keys in one Redis hash slot without exposing names or peer addresses.
	space := sha256.Sum256([]byte(database))
	prefix := "cscan:login:v1:{" + hex.EncodeToString(space[:]) + "}:"
	if client != nil {
		client = client.WithTimeout(loginStoreTimeout)
	}
	return loginBackoff{client, []string{prefix + "state", prefix + "recent"}}
}

func loginBucketKey(remote, username string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	digest := sha256.Sum256([]byte(host + "\x00" + strings.TrimSpace(username)))
	return hex.EncodeToString(digest[:])
}

// Both phases run atomically on the Redis clock. An attempt ID makes replayed
// commands idempotent and fences late completions after success or lease expiry.
// Keep the original per-service memory bound. Each bucket contains at most
// loginThreshold reservations. Reap expired buckets in small, bounded batches.
var loginState = redis.NewScript(`
local state, recent = KEYS[1], KEYS[2]
local action, key, id = ARGV[1], ARGV[2], ARGV[3]
local window, threshold, capacity, lease = tonumber(ARGV[4]), tonumber(ARGV[5]), tonumber(ARGV[6]), tonumber(ARGV[7])
local clock = redis.call("TIME")
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)

-- Do not admit new attempts if one of the two keys has been evicted.
-- Let the surviving key expire without extending its lifetime.
if redis.call("HLEN", state) ~= redis.call("ZCARD", recent) then
    return redis.error_reply("inconsistent login state")
end
local function remove(k)
    redis.call("HDEL", state, k)
    redis.call("ZREM", recent, k)
end

for _, k in ipairs(redis.call("ZRANGEBYSCORE", recent, "-inf", now-window, "LIMIT", 0, 16)) do
    remove(k)
end
local raw = redis.call("HGET", state, key)
local bucket = raw and cjson.decode(raw)
if bucket and bucket.updated <= now-window then
    remove(key)
    bucket = nil
end
if not bucket then
    if action ~= "begin" then return 0 end
    if redis.call("ZCARD", recent) >= capacity then
        local reusable = redis.call("ZRANGEBYSCORE", recent, "-inf", now, "LIMIT", 0, 1)
        if not reusable[1] then return 1000 end
        remove(reusable[1])
    end
    bucket = {failures=0, due=0, live={}}
end
local pending = 0
for token, expiry in pairs(bucket.live) do
    if expiry <= now then bucket.live[token] = nil else pending = pending + 1 end
end
if action == "begin" then
    if bucket.live[id] then return 0 end
    if bucket.due > now then return bucket.due-now end
    if pending >= math.max(1, threshold-bucket.failures) then return 1000 end
    bucket.live[id] = now + lease
else
    if not bucket.live[id] then return 0 end
    bucket.live[id] = nil
    if action == "success" or (action == "release" and pending == 1 and bucket.failures == 0) then
        remove(key)
        return 0
    end
    if action == "failure" then
        bucket.failures = math.min(threshold + 6, bucket.failures + 1)
        if bucket.failures >= threshold then
            bucket.due = now + 1000 * math.min(60, 2^(bucket.failures-threshold))
        end
    end
end
-- Sort by earliest safe eviction, independent of the inactivity deadline.
local reusableAt = math.max(now, bucket.due)
for _, expiry in pairs(bucket.live) do reusableAt = math.max(reusableAt, expiry) end
bucket.updated = now
redis.call("HSET", state, key, cjson.encode(bucket))
redis.call("ZADD", recent, reusableAt, key)
redis.call("PEXPIRE", state, window)
redis.call("PEXPIRE", recent, window)
return 0
`)

func (b loginBackoff) apply(ctx context.Context, attempt loginAttempt, action string) (time.Duration, error) {
	if b.store == nil {
		return 0, errors.New("login backoff store unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, loginStoreTimeout)
	defer cancel()
	delay, err := loginState.Run(ctx, b.store, b.keys, action, attempt.bucket, attempt.id,
		loginWindow.Milliseconds(), loginThreshold, loginBuckets, loginLease.Milliseconds()).Int64()
	return time.Duration(delay) * time.Millisecond, err
}

func (b loginBackoff) begin(ctx context.Context, key string) (loginAttempt, time.Duration, error) {
	a := loginAttempt{key, uuid.NewString()}
	wait, err := b.apply(ctx, a, "begin")
	return a, wait, err
}

func (b loginBackoff) finish(ctx context.Context, attempt loginAttempt, code int) {
	action := "release"
	switch code {
	case 0:
		action = "success"
	case http.StatusUnauthorized:
		action = "failure"
	}
	// Client cancellation must not discard a completed authentication result.
	if _, err := b.apply(context.WithoutCancel(ctx), attempt, action); err != nil {
		logx.Errorf("login backoff update failed: %T", err)
	}
}

func retryLoginLater(w http.ResponseWriter, wait time.Duration) {
	w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
	response.StatusError(w, http.StatusTooManyRequests, "登录尝试过于频繁，请稍后重试")
}
