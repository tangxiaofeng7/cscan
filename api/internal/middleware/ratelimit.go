package middleware

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"cscan/pkg/response"
)

// tokenBucket 固定窗口限流桶：在 window 时间窗内最多允许 limit 次请求，
// 超过即拒绝（返回 429）。进程内实现，按 tokenId 维度隔离（key 缺失时回退 userId/IP）。
type tokenBucket struct {
	limit       int
	window      time.Duration
	mu          sync.Mutex
	count       int
	windowStart time.Time
}

// take 返回零表示已扣减配额，否则返回当前窗口剩余时间。
func (b *tokenBucket) take() time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := time.Now()
	if now.Sub(b.windowStart) >= b.window {
		// 窗口已滚动，重置计数
		b.windowStart = now
		b.count = 0
	}
	if b.count >= b.limit {
		return b.window - now.Sub(b.windowStart)
	}
	b.count++
	return 0
}

const maxRateLimitBuckets = 8192

// TokenRateLimiter 按 key 维度维护固定窗口限流桶。
type TokenRateLimiter struct {
	limit    int
	window   time.Duration
	mu       sync.Mutex
	buckets  map[string]*tokenBucket
	overflow tokenBucket
	stopCh   chan struct{}
	stopOnce sync.Once
}

// NewTokenRateLimiter 创建限流器。limit 为窗口内最大请求数，window 为窗口时长。
// 修复 M-22：启动后台 goroutine 定期清理过期 bucket，避免 map 永久增长。
func NewTokenRateLimiter(limit int, window time.Duration) *TokenRateLimiter {
	if limit <= 0 {
		limit = 60
	}
	if window <= 0 {
		window = time.Minute
	}
	l := &TokenRateLimiter{
		limit:    limit,
		window:   window,
		buckets:  make(map[string]*tokenBucket),
		overflow: tokenBucket{limit: limit, window: window, windowStart: time.Now()},
		stopCh:   make(chan struct{}),
	}
	go l.evictLoop()
	return l
}

// Stop 停止后台清理 goroutine
func (l *TokenRateLimiter) Stop() {
	l.stopOnce.Do(func() { close(l.stopCh) })
}

// evictLoop 定期清理已超过多个窗口未使用的 bucket，防止 map 无限增长
func (l *TokenRateLimiter) evictLoop() {
	// 清理周期为窗口时长的 2 倍
	ticker := time.NewTicker(l.window * 2)
	defer ticker.Stop()
	for {
		select {
		case <-l.stopCh:
			return
		case <-ticker.C:
			l.evict()
		}
	}
}

func (l *TokenRateLimiter) evict() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	// 超过 2 倍窗口时长未活动的 bucket 可安全删除
	expireBefore := now.Add(-2 * l.window)
	for k, b := range l.buckets {
		b.mu.Lock()
		expired := b.windowStart.Before(expireBefore)
		b.mu.Unlock()
		if expired {
			delete(l.buckets, k)
		}
	}
}

func (l *TokenRateLimiter) take(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	// 取桶和计数必须与清理互斥，否则可能在已经移除的旧桶上计数。
	return l.bucketLocked(key).take()
}

func (l *TokenRateLimiter) bucketLocked(key string) *tokenBucket {
	b, ok := l.buckets[key]
	if !ok {
		// 认证前的 key 未经验证。满额后共用后备桶，不能无限分配，也不清空活跃用户的配额。
		if len(l.buckets) >= maxRateLimitBuckets {
			return &l.overflow
		}
		b = &tokenBucket{limit: l.limit, window: l.window, windowStart: time.Now()}
		l.buckets[key] = b
	}
	return b
}

// Allow consumes a slot under the same lock used for stale bucket eviction.
func (l *TokenRateLimiter) Allow(key string) bool {
	return l.take(key) == 0
}

func rateLimited(w http.ResponseWriter, retry time.Duration, msg string) {
	seconds := 1 + int64((retry-1)/time.Second)
	w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
	response.StatusError(w, http.StatusTooManyRequests, msg)
}

// Handle 返回限流中间件：在 next 之前校验配额，超限返回 HTTP 429。
// key 优先级：tokenId > userId > 客户端 IP（与 PAT 认证链对应）。
func (l *TokenRateLimiter) Handle(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := GetTokenId(r.Context())
		if key == "" {
			key = GetUserId(r.Context())
		}
		if key == "" {
			key = clientIP(r)
		}
		if key == "" {
			// 无法识别调用方，直接放行（不应发生，auth 已拦截匿名请求）
			next(w, r)
			return
		}
		if retry := l.take(key); retry > 0 {
			rateLimited(w, retry, "请求过于频繁，请稍后重试")
			return
		}
		next(w, r)
	}
}
