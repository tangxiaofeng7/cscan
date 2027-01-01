package logic

import (
	"encoding/json"
	"strings"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	"github.com/redis/go-redis/v9"
)

func installStore(t *testing.T) (*WorkerInstallLogic, *miniredis.Miniredis) {
	t.Helper()
	cache := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	s := &svc.ServiceContext{RedisClient: client, WorkerDefaultKey: "local-default"}
	s.Config.Mongo.Uri = "private-mongo-fixture"
	s.Config.Redis.Pass = "private-redis-fixture"
	return NewWorkerInstallLogic(t.Context(), s), cache
}

const installKeyFixture = "cscan:worker:install_key"

func TestWorkerInstallStorageFailures(t *testing.T) {
	for _, failure := range []string{"read", "create", "refresh", "register", "empty"} {
		t.Run(failure, func(t *testing.T) {
			l, cache := installStore(t)
			if failure == "read" || failure == "refresh" {
				if err := cache.Set(installKeyFixture, "previous"); err != nil {
					t.Fatal(err)
				}
			}
			if failure == "empty" {
				if err := cache.Set(installKeyFixture, ""); err != nil {
					t.Fatal(err)
				}
			}
			cache.Server().SetPreHook(func(c *server.Peer, cmd string, args ...string) bool {
				if failure == "empty" {
					return false
				}
				if (failure == "read" && strings.EqualFold(cmd, "get")) || (failure != "read" && strings.HasPrefix(strings.ToUpper(cmd), "SET")) {
					c.WriteError("ERR private-storage-fixture")
					return true
				}
				return false
			})
			switch failure {
			case "register":
				res, err := l.ValidateInstallKey(&types.WorkerValidateKeyReq{InstallKey: "local-default", WorkerName: "test"})
				if err != nil || res.Code != 503 || res.Valid || strings.Contains(res.Msg, "fixture") {
					t.Error("unpersisted registration reported valid or exposed error")
				}
			case "refresh":
				res, err := l.RefreshInstallKey()
				if err != nil || res.Code != 503 || res.InstallKey != "" || strings.Contains(res.Msg, "fixture") {
					t.Error("failed rotation returned a credential or exposed error")
				}
			default:
				res, err := l.GetInstallCommand(&types.WorkerInstallCommandReq{})
				if err != nil || res.Code != 503 || res.InstallKey != "" || len(res.Commands) != 0 ||
					res.MongoUri != "" || res.RedisPassword != "" || strings.Contains(res.Msg, "fixture") {
					t.Error("invalid credential state returned instructions or secrets")
				}
			}
			if failure == "read" || failure == "refresh" {
				if old, err := cache.Get(installKeyFixture); err != nil || old != "previous" {
					t.Error("overwrote previous credential")
				}
			}
		})
	}
}

func TestWorkerInstallConcurrentFirstRead(t *testing.T) {
	l, cache := installStore(t)
	// Another request commits its key after the initial read, just before this write.
	cache.Server().SetPreHook(func(c *server.Peer, cmd string, args ...string) bool {
		if strings.HasPrefix(strings.ToUpper(cmd), "SET") {
			if err := cache.Set(installKeyFixture, "first-writer"); err != nil {
				t.Error(err)
			}
		}
		return false
	})
	res, err := l.GetInstallCommand(&types.WorkerInstallCommandReq{})
	stored, readErr := cache.Get(installKeyFixture)
	if err != nil || readErr != nil || res.Code != 0 || res.InstallKey != "first-writer" || stored != res.InstallKey {
		t.Error("first writer's credential was replaced")
	}
}

func TestWorkerInstallStorageRoundTrip(t *testing.T) {
	l, cache := installStore(t)
	first, err := l.GetInstallCommand(&types.WorkerInstallCommandReq{})
	if err != nil || first.Code != 0 || first.InstallKey == "" {
		t.Fatal("init failed")
	}
	again, err := l.GetInstallCommand(&types.WorkerInstallCommandReq{})
	if err != nil || again.InstallKey != first.InstallKey {
		t.Fatal("unexpected rotation")
	}
	next, err := l.RefreshInstallKey()
	if err != nil || next.Code != 0 || next.InstallKey == "" || next.InstallKey == first.InstallKey {
		t.Fatal("rotation failed")
	}
	req := &types.WorkerValidateKeyReq{InstallKey: first.InstallKey, WorkerName: "local-test", WorkerOS: "test\"os"}
	old, err := l.ValidateInstallKey(req)
	if err != nil || old.Valid || old.Code != 401 {
		t.Fatal("old credential accepted")
	}
	req.InstallKey = next.InstallKey
	res, err := l.ValidateInstallKey(req)
	if err != nil || !res.Valid || res.Code != 0 {
		t.Fatal("registration failed")
	}
	raw, err := cache.Get("cscan:worker:register:local-test")
	var info map[string]string
	if err != nil || json.Unmarshal([]byte(raw), &info) != nil || info["os"] != req.WorkerOS {
		t.Error("stored registration is invalid")
	}
}
