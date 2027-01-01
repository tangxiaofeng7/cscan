package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/api/internal/svc"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

// Intercept Redis GET before any network I/O, preserving the request context.
type authRedisHook redis.ProcessHook

func (hook authRedisHook) ProcessHook(redis.ProcessHook) redis.ProcessHook {
	return redis.ProcessHook(hook)
}

func (authRedisHook) DialHook(redis.DialHook) redis.DialHook {
	return func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("unexpected Redis connection")
	}
}

func (authRedisHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

func TestWorkerAuthDistinguishesRedisOutage(t *testing.T) {
	const key = "unit-test-key"
	for _, tc := range []struct {
		name, stored string
		err          error
		status       int
	}{
		{"missing", "", redis.Nil, http.StatusUnauthorized},
		{"empty", "", nil, http.StatusUnauthorized},
		{"different", "another", nil, http.StatusUnauthorized},
		{"timeout", "", context.DeadlineExceeded, http.StatusServiceUnavailable},
		{"unavailable", "", errors.New("private Redis details"), http.StatusServiceUnavailable},
		{"valid", key, nil, http.StatusNoContent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := redis.NewClient(&redis.Options{})
			t.Cleanup(func() { require.NoError(t, client.Close()) })
			checked := false
			client.AddHook(authRedisHook(func(ctx context.Context, cmd redis.Cmder) error {
				checked = true
				require.Equal(t, "get", cmd.Name())
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				require.LessOrEqual(t, time.Until(deadline), 3*time.Second)
				cmd.(*redis.StringCmd).SetVal(tc.stored)
				return tc.err
			}))
			auth := NewWorkerAuthMiddleware(&svc.ServiceContext{RedisClient: client})
			r := httptest.NewRequest(http.MethodPost, "/", nil)
			r.Header.Set("X-Worker-Key", key)
			w := httptest.NewRecorder()
			called := false
			auth.Handle(func(w http.ResponseWriter, _ *http.Request) {
				called = true
				w.WriteHeader(http.StatusNoContent)
			})(w, r)
			require.True(t, checked)
			require.Equal(t, tc.status, w.Code)
			require.Equal(t, tc.status == http.StatusNoContent, called)
			if !called {
				var result struct {
					Code int `json:"code"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
				require.Equal(t, tc.status, result.Code)
				require.NotContains(t, w.Body.String(), key)
				require.NotContains(t, w.Body.String(), "private Redis details")
			}
		})
	}
}
