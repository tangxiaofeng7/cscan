package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cscan/internal/model"
)

func TestLimiterBoundsAndConcurrentRequests(t *testing.T) {
	limiter := NewTokenRateLimiter(3, time.Minute)
	t.Cleanup(limiter.Stop)
	var wg sync.WaitGroup
	var accepted atomic.Int32
	for range 64 {
		wg.Go(func() {
			if limiter.take("first") == 0 {
				accepted.Add(1)
			}
		})
	}
	wg.Wait()
	if got := accepted.Load(); got != 3 {
		t.Fatalf("concurrent accepts = %d", got)
	}
	for i := 1; i < maxRateLimitBuckets; i++ {
		limiter.take(strconv.Itoa(i))
	}
	for i := range 6 {
		if allowed := limiter.take("overflow"+strconv.Itoa(i)) == 0; allowed != (i < 3) {
			t.Fatal("overflow lost its bound")
		}
	}
	if limiter.take("first") == 0 {
		t.Fatal("first bucket lost its limit")
	}
	for range 8 {
		wg.Go(limiter.Stop)
	}
	wg.Wait()
	limiter.mu.Lock()
	if len(limiter.buckets) != maxRateLimitBuckets {
		t.Error("too many buckets")
	}
	limiter.buckets["first"].windowStart = time.Now().Add(-3 * time.Minute)
	limiter.mu.Unlock()
	limiter.evict()
	if limiter.take("first") != 0 {
		t.Fatal("expired entry did not free a slot")
	}
}

func TestPATRateLimitPrecedesLookup(t *testing.T) {
	limiter := NewTokenRateLimiter(1, time.Minute)
	t.Cleanup(limiter.Stop)
	mw := buildMW(nil).WithRateLimiter(limiter)
	lookup := mw.PATLookup
	lookups := 0
	mw.PATLookup = func(ctx context.Context, token string) (PATIdentity, error) {
		lookups++
		return lookup(ctx, token)
	}
	h := mw.Handle(func(w http.ResponseWriter, r *http.Request) { t.Fatal("unexpected downstream handler") })
	for _, want := range []int{401, 429} {
		r := httptest.NewRequest("GET", "/api/v1/user/profile/get", nil)
		r.Header.Set("Authorization", "Bearer cscan_pat_example")
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != want {
			t.Fatalf("status %d, want %d", w.Code, want)
		}
		if want == 429 && w.Header().Get("Retry-After") == "" {
			t.Fatal("missing retry delay")
		}
	}
	if lookups != 1 {
		t.Fatalf("lookups = %d", lookups)
	}
}

func TestTokenRateLimiter(t *testing.T) {
	limit := 2
	limiter := NewTokenRateLimiter(limit, time.Second)
	t.Cleanup(limiter.Stop)
	next := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }
	h := limiter.Handle(next)

	key := "tok-openapi-1"
	allowed := func() int {
		r := httptest.NewRequest(http.MethodGet, "/x", nil).
			WithContext(context.WithValue(context.Background(), TokenIdKey, key))
		w := httptest.NewRecorder()
		h(w, r)
		return w.Code
	}

	// 前 limit 次应通过
	for i := 0; i < limit; i++ {
		if code := allowed(); code != http.StatusOK {
			t.Fatalf("request %d: expected 200, got %d", i, code)
		}
	}
	// 第 limit+1 次应被限流
	if code := allowed(); code != http.StatusTooManyRequests {
		t.Fatalf("expected 429, got %d", code)
	}

	// 不同 key 不受影响
	other := httptest.NewRequest(http.MethodGet, "/x", nil).
		WithContext(context.WithValue(context.Background(), TokenIdKey, "tok-openapi-2"))
	w := httptest.NewRecorder()
	h(w, other)
	if w.Code != http.StatusOK {
		t.Fatalf("different key: expected 200, got %d", w.Code)
	}
}

func TestTokenRateLimiterFallback(t *testing.T) {
	limiter := NewTokenRateLimiter(1, time.Second)
	t.Cleanup(limiter.Stop)
	next := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }
	h := limiter.Handle(next)

	// 无 tokenId 时回退 userId
	r1 := httptest.NewRequest(http.MethodGet, "/x", nil).
		WithContext(context.WithValue(context.Background(), UserIdKey, "user-9"))
	w1 := httptest.NewRecorder()
	h(w1, r1)
	if w1.Code != http.StatusOK {
		t.Fatalf("user-key first: expected 200, got %d", w1.Code)
	}
	r2 := httptest.NewRequest(http.MethodGet, "/x", nil).
		WithContext(context.WithValue(context.Background(), UserIdKey, "user-9"))
	w2 := httptest.NewRecorder()
	h(w2, r2)
	if w2.Code != http.StatusTooManyRequests {
		t.Fatalf("user-key second: expected 429, got %d", w2.Code)
	}
	if retry := w2.Header().Get("Retry-After"); retry != "1" {
		t.Errorf("one second window, got Retry-After %q", retry)
	}
}

type rejectionRecorder struct {
	*httptest.ResponseRecorder
	statuses    []int
	contentType string
}

func (w *rejectionRecorder) WriteHeader(status int) {
	w.statuses = append(w.statuses, status)
	if len(w.statuses) == 1 {
		w.contentType = w.Header().Get("Content-Type")
	}
	w.ResponseRecorder.WriteHeader(status)
}

func TestRejectionResponse(t *testing.T) {
	limiter := NewTokenRateLimiter(1, time.Minute)
	t.Cleanup(limiter.Stop)
	m := &AuthMiddleware{RateLimiter: limiter}
	next := func(http.ResponseWriter, *http.Request) { t.Fatal("unexpected handler call") }
	req := httptest.NewRequest("GET", "/", nil)
	const key = "fixture"
	if !limiter.Allow("pat:"+model.HashPAT(key)) || !limiter.Allow(clientIP(req)) {
		t.Fatal("initial allowance missing")
	}
	for _, tc := range []struct {
		name   string
		status int
		send   http.HandlerFunc
	}{
		{"public read failure", 503, PublicConfigRead(func(context.Context) (*string, error) { return nil, context.Canceled })},
		{"anonymous", 401, m.Handle(next)},
		{"denied", 403, m.RequireAdmin(next)},
		{"unavailable", 503, func(w http.ResponseWriter, _ *http.Request) { sessionUnavailable(w) }},
		{"limit", 429, limiter.Handle(next)},
		{"PAT limit", 429, func(w http.ResponseWriter, r *http.Request) { m.handlePAT(w, r, key, next) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := &rejectionRecorder{ResponseRecorder: httptest.NewRecorder()}
			tc.send(w, req)
			if len(w.statuses) != 1 || w.statuses[0] != tc.status || w.contentType != "application/json" {
				t.Errorf("headers %v, content type %q", w.statuses, w.contentType)
			}
			if tc.status == 429 && w.Header().Get("Retry-After") != "60" {
				t.Error("missing Retry-After")
			}
			var result struct {
				Code int
				Msg  string
			}
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Code != tc.status || result.Msg == "" {
				t.Error("invalid rejection")
			}
		})
	}
}
