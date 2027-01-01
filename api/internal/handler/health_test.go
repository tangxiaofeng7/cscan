package handler

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestBoundedHealthChecks(t *testing.T) {
	for _, tc := range []struct {
		name                string
		stop, timeout, fail int
		want, calls         int
	}{
		{name: "healthy", want: 200, calls: 2},
		{name: "MongoDB rejection", fail: 1, want: 503, calls: 1},
		{name: "Redis rejection", fail: 2, want: 503, calls: 2},
		{name: "MongoDB timeout", timeout: 1, want: 503, calls: 1},
		{name: "Redis timeout", timeout: 2, want: 503, calls: 2},
		{name: "already canceled", stop: -1, want: 503},
		{name: "canceled between checks", stop: 1, want: 503, calls: 1},
		{name: "late success", stop: 2, want: 503, calls: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.stop < 0 {
				cancel()
			}
			budget := healthTimeout
			if tc.timeout != 0 {
				budget = 40 * time.Millisecond
			}
			var first context.Context
			calls := 0
			probe := func(i int) func(context.Context) error {
				return func(ctx context.Context) error {
					calls++
					require.Equal(t, i, calls)
					if i == 1 {
						first = ctx
						deadline, ok := ctx.Deadline()
						require.True(t, ok)
						require.LessOrEqual(t, time.Until(deadline), budget)
					} else {
						require.Same(t, first, ctx)
					}
					switch {
					case tc.stop == i:
						cancel()
					case tc.timeout == i:
						<-ctx.Done()
						require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
					case tc.fail == i:
						return errors.New("private fixture details")
					}
					return nil
				}
			}
			w := httptest.NewRecorder()
			healthChecks(budget, probe(1), probe(2))(w, httptest.NewRequestWithContext(parent, http.MethodGet, "/health", nil))
			require.Equal(t, tc.calls, calls)
			require.Equal(t, tc.want, w.Code)
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			require.NotContains(t, w.Body.String(), "private fixture details")
			if first != nil {
				require.Error(t, first.Err())
			}
			if tc.want == 200 {
				require.JSONEq(t, `{"code":0,"msg":"healthy","data":{"status":"ok"}}`, w.Body.String())
			} else {
				require.Contains(t, w.Body.String(), `"code":503`)
			}
		})
	}
}

func TestBoundedHealthRedisOptions(t *testing.T) {
	source := &redis.Options{
		Addr: "fixture.invalid:1234", Password: "fixture", DB: 3,
		MinIdleConns: 10, PoolSize: 100, MaxRetries: 3, DialTimeout: 5 * time.Second,
		Dialer: func(context.Context, string, string) (net.Conn, error) { t.Fatal("unexpected dial"); return nil, nil },
	}
	opts := healthRedisOptions(source)
	require.True(t, opts.ContextTimeoutEnabled)
	require.Equal(t, source.Addr, opts.Addr)
	require.Equal(t, source.DB, opts.DB)
	require.Equal(t, source.Password, opts.Password)
	require.Nil(t, opts.Dialer)
	require.Equal(t, healthTimeout, opts.DialTimeout)
	require.Zero(t, opts.MinIdleConns)
	require.Equal(t, 2, opts.MaxActiveConns)
	require.Equal(t, -1, opts.MaxRetries)
	require.False(t, source.ContextTimeoutEnabled)
	require.Equal(t, 10, source.MinIdleConns)
	require.Equal(t, 3, source.MaxRetries)
	require.NotNil(t, source.Dialer)
}
