package user

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/svc"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func backoffFixture(t *testing.T) (*miniredis.Miniredis, loginBackoff, loginBackoff) {
	t.Helper()
	server := miniredis.RunT(t)
	server.SetTime(time.Unix(1700000000, 0))
	makeClient := func() loginBackoff {
		client := redis.NewClient(&redis.Options{Addr: server.Addr(), MaxRetries: -1})
		t.Cleanup(func() { require.NoError(t, client.Close()) })
		return newLoginBackoff(client, "isolated-auth-db")
	}
	return server, makeClient(), makeClient()
}

func admitLogin(t *testing.T, b loginBackoff, key string) loginAttempt {
	t.Helper()
	a, wait, err := b.begin(t.Context(), key)
	require.NoError(t, err)
	require.Zero(t, wait)
	return a
}

// Use synthetic result codes, separate Redis clients and the server clock.
// No accounts or running authentication services are needed.
func TestLoginBackoff(t *testing.T) {
	server, a, b := backoffFixture(t)
	ctx := t.Context()
	now := time.Unix(1700000000, 0)
	key := loginBucketKey("192.0.2.1:123", "sample-name")
	require.Equal(t, key, loginBucketKey("192.0.2.1:987", "  sample-name  "))
	for i := 0; i < loginThreshold-1; i++ {
		a.finish(ctx, admitLogin(t, a, key), http.StatusUnauthorized)
	}
	for _, seconds := range []int{1, 2, 4, 8, 16, 32, 60, 60} {
		attempt := admitLogin(t, b, key)
		b.finish(ctx, attempt, http.StatusUnauthorized)
		// A retried final write must not count the same result twice.
		b.finish(ctx, attempt, http.StatusUnauthorized)
		_, wait, err := a.begin(ctx, key)
		require.NoError(t, err)
		require.Equal(t, time.Duration(seconds)*time.Second, wait)
		now = now.Add(wait)
		server.SetTime(now)
	}
	server.SetTime(now.Add(-time.Second))
	for _, other := range []string{loginBucketKey("192.0.2.1:123", "other"), loginBucketKey("192.0.2.2:123", "sample-name")} {
		a.finish(ctx, admitLogin(t, a, other), 0)
	}
	isolated := newLoginBackoff(a.store, "another-db")
	isolated.finish(ctx, admitLogin(t, isolated, key), 0)
	dump := server.Dump()
	require.NotContains(t, dump, "sample-name")
	require.NotContains(t, dump, "192.0.2.1")
	require.NotContains(t, dump, "isolated-auth-db")
	server.SetTime(now)
	b.finish(ctx, admitLogin(t, b, key), 0)
	require.Empty(t, server.Keys())
	for range loginThreshold {
		b.finish(ctx, admitLogin(t, b, key), http.StatusUnauthorized)
	}
	server.SetTime(now.Add(loginWindow))
	a.finish(ctx, admitLogin(t, a, key), http.StatusServiceUnavailable)
	require.Empty(t, server.Keys())
}

func TestLoginBackoffConcurrentLimit(t *testing.T) {
	_, a, b := backoffFixture(t)
	key := loginBucketKey("192.0.2.1:123", "sample")
	type result struct {
		attempt loginAttempt
		wait    time.Duration
		err     error
	}
	replies := make(chan result, loginThreshold*2)
	start := make(chan struct{})
	for _, limiter := range []loginBackoff{a, b} {
		for range loginThreshold {
			go func() {
				<-start
				attempt, wait, err := limiter.begin(t.Context(), key)
				replies <- result{attempt, wait, err}
			}()
		}
	}
	close(start)
	var allowed []loginAttempt
	for range cap(replies) {
		reply := <-replies
		require.NoError(t, reply.err)
		if reply.wait == 0 {
			allowed = append(allowed, reply.attempt)
		} else {
			require.Equal(t, time.Second, reply.wait)
		}
	}
	require.Len(t, allowed, loginThreshold)
	// A success clears the bucket. Older results must not affect a new attempt.
	a.finish(t.Context(), allowed[0], 0)
	current := admitLogin(t, b, key)
	for _, old := range allowed[1:] {
		a.finish(t.Context(), old, http.StatusUnauthorized)
	}
	b.finish(t.Context(), current, http.StatusUnauthorized)
	a.finish(t.Context(), admitLogin(t, a, key), 0)
	w := httptest.NewRecorder()
	retryLoginLater(w, 1500*time.Millisecond)
	require.Equal(t, http.StatusTooManyRequests, w.Code)
	require.Equal(t, "2", w.Header().Get("Retry-After"))
	require.JSONEq(t, `{"code":429,"msg":"登录尝试过于频繁，请稍后重试"}`, w.Body.String())
}

func TestLoginBackoffInterruptedAndCancelled(t *testing.T) {
	server, a, b := backoffFixture(t)
	key := loginBucketKey("192.0.2.11:2345", "sample")
	var stale loginAttempt
	for range loginThreshold {
		stale = admitLogin(t, a, key)
	}
	server.SetTime(time.Unix(1700000000, 0).Add(loginLease))
	active := admitLogin(t, b, key)
	a.finish(t.Context(), stale, 0)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b.finish(ctx, active, http.StatusUnauthorized)
	a.finish(ctx, admitLogin(t, a, key), http.StatusServiceUnavailable)
	for range loginThreshold - 1 {
		a.finish(ctx, admitLogin(t, a, key), http.StatusUnauthorized)
	}
	_, wait, err := b.begin(t.Context(), key)
	require.NoError(t, err)
	require.Equal(t, time.Second, wait)
	for _, k := range server.Keys() {
		require.Equal(t, loginWindow, server.TTL(k))
	}
	server.FastForward(loginWindow)
	require.Empty(t, server.Keys())
}

func TestLoginBackoffHandler(t *testing.T) {
	server, a, b := backoffFixture(t)
	remote := "192.0.2.101:8080"
	key := loginBucketKey(remote, "sample")
	for range loginThreshold {
		a.finish(t.Context(), admitLogin(t, a, key), http.StatusUnauthorized)
	}
	// Leave the database model nil. No authentication lookup should occur.
	isolated := &svc.ServiceContext{RedisClient: b.store}
	isolated.Config.Mongo.DbName = "isolated-auth-db"
	handler := LoginHandler(isolated)
	send := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/v1/login", strings.NewReader(`{"username":"  sample  ","password":"unused-fixture"}`))
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", "198.51.100.7")
		response := httptest.NewRecorder()
		handler(response, req)
		return response
	}
	reply := send()
	require.Equal(t, http.StatusTooManyRequests, reply.Code)
	require.Equal(t, "1", reply.Header().Get("Retry-After"))
	server.SetError("ERR synthetic-private-store-detail")
	reply = send()
	require.Equal(t, http.StatusServiceUnavailable, reply.Code)
	require.JSONEq(t, `{"code":503,"msg":"认证服务暂时不可用，请稍后重试"}`, reply.Body.String())
	handler = LoginHandler(&svc.ServiceContext{})
	require.Equal(t, http.StatusServiceUnavailable, send().Code)
}

func TestLoginBackoffCapacity(t *testing.T) {
	server, a, b := backoffFixture(t)
	ctx := t.Context()
	const capacity = 18
	run := func(key, action string) int64 {
		t.Helper()
		wait, err := loginState.Run(ctx, a.store, a.keys, action, key, "ticket",
			loginWindow.Milliseconds(), loginThreshold, capacity, loginLease.Milliseconds()).Int64()
		require.NoError(t, err)
		return wait
	}

	// The oldest sixteen slots are busy. The seventeenth is in backoff.
	for i := range 16 {
		require.Zero(t, run(fmt.Sprint("live-", i), "begin"))
	}
	for range loginThreshold {
		require.Zero(t, run("waiting", "begin"))
		require.Zero(t, run("waiting", "failure"))
	}
	require.Zero(t, run("idle", "begin"))
	require.Zero(t, run("idle", "failure"))
	require.Zero(t, run("new", "begin"))
	require.False(t, b.store.HExists(ctx, b.keys[0], "idle").Val())
	require.EqualValues(t, capacity, b.store.HLen(ctx, b.keys[0]).Val())
	require.EqualValues(t, capacity, b.store.ZCard(ctx, b.keys[1]).Val())
	require.EqualValues(t, 1000, run("waiting", "begin"))
	require.EqualValues(t, 1000, run("no-space", "begin"))
	server.SetTime(time.Unix(1700000001, 0))
	require.Zero(t, run("has-space", "begin"))
	require.False(t, b.store.HExists(ctx, b.keys[0], "waiting").Val())
	require.True(t, b.store.HExists(ctx, b.keys[0], "live-0").Val())
}

func TestLoginBackoffLostKey(t *testing.T) {
	for missing := range 2 {
		t.Run(fmt.Sprint(missing), func(t *testing.T) {
			server, a, b := backoffFixture(t)
			ctx := t.Context()
			key := loginBucketKey("192.0.2.1:321", "sample")
			a.finish(ctx, admitLogin(t, a, key), http.StatusUnauthorized)
			require.NoError(t, a.store.Del(ctx, a.keys[missing]).Err())
			server.FastForward(time.Minute)
			_, _, err := b.begin(ctx, key)
			require.Error(t, err)
			require.Equal(t, loginWindow-time.Minute, server.TTL(a.keys[1-missing]))
			server.FastForward(loginWindow - time.Minute)
			b.finish(ctx, admitLogin(t, b, key), 0)
			require.Empty(t, server.Keys())
		})
	}
}

func TestLoginRejectionHeaders(t *testing.T) {
	w := httptest.NewRecorder()
	retryLoginLater(w, 1500*time.Millisecond)
	require.Equal(t, 429, w.Code)
	require.Equal(t, "2", w.Header().Get("Retry-After"))
	require.JSONEq(t, `{"code":429,"msg":"登录尝试过于频繁，请稍后重试"}`, w.Body.String())
	w = httptest.NewRecorder()
	loginUnavailable(w)
	require.Equal(t, 503, w.Code)
	require.JSONEq(t, `{"code":503,"msg":"认证服务暂时不可用，请稍后重试"}`, w.Body.String())
}
