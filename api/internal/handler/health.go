package handler

import (
	"context"
	"net/http"
	"time"

	"cscan/api/internal/svc"

	"github.com/redis/go-redis/v9"
	"github.com/redis/go-redis/v9/maintnotifications"
)

const healthTimeout = 2 * time.Second

func healthRedisOptions(source *redis.Options) *redis.Options {
	// The shared client's Options are read-only. Its default dialer also
	// captures the original timeouts, so let NewClient build a fresh one.
	opts := *source
	opts.ContextTimeoutEnabled = true
	opts.Dialer, opts.DialTimeout, opts.DialerRetries = nil, healthTimeout, 1
	opts.ReadTimeout, opts.WriteTimeout, opts.PoolTimeout = healthTimeout, healthTimeout, healthTimeout
	opts.PoolSize, opts.MaxActiveConns, opts.MinIdleConns, opts.MaxRetries = 2, 2, 0, -1
	opts.MaintNotificationsConfig = &maintnotifications.Config{Mode: maintnotifications.ModeDisabled}
	opts.PushNotificationProcessor = nil
	return &opts
}

func newHealthHandler(s *svc.ServiceContext) (http.HandlerFunc, func()) {
	probe := redis.NewClient(healthRedisOptions(s.RedisClient.Options()))
	return healthChecks(healthTimeout,
		func(ctx context.Context) error { return s.MongoClient.Ping(ctx, nil) },
		func(ctx context.Context) error { return probe.Ping(ctx).Err() },
	), func() { _ = probe.Close() }
}

func healthChecks(timeout time.Duration, mongoPing, redisPing func(context.Context) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		// Both checks consume the same budget. Never start the next check
		// after cancellation or accept a success returned past the deadline.
		healthy := func(ping func(context.Context) error) bool {
			if ctx.Err() != nil {
				return false
			}
			return ping(ctx) == nil && ctx.Err() == nil
		}
		if !healthy(mongoPing) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":503,"msg":"MongoDB unhealthy","data":null}`))
			return
		}
		if !healthy(redisPing) {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":503,"msg":"Redis unhealthy","data":null}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"msg":"healthy","data":{"status":"ok"}}`))
	}
}
