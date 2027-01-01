package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestMCPJobOwnershipMongo(t *testing.T) {
	cache := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	s := &svc.ServiceContext{MongoDB: testdb.Open(t), RedisClient: client}
	owner, other := primitive.NewObjectID(), primitive.NewObjectID()
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, owner.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
	job := uuid.NewString()
	assertOwner := func(user primitive.ObjectID, version int64, kind MCPJobKind, want bool) {
		t.Helper()
		got, err := OwnsMCPJob(ctx, client, user, version, kind, job)
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
	cfg := model.MCPConfig{}
	save := func(enabled bool, tools []string) {
		t.Helper()
		cfg.Enabled, cfg.AllowedTools = enabled, tools
		var err error
		cfg, err = model.SaveMCPConfig(ctx, s.MongoDB, cfg, owner.Hex())
		require.NoError(t, err)
	}
	require.False(t, BindMCPJob(ctx, s, FingerprintJob, job)) // default config
	save(false, model.MCPJobTools())
	require.False(t, BindMCPJob(ctx, s, FingerprintJob, job))
	save(true, []string{model.MCPValidationResult})
	BindMCPJob(ctx, s, FingerprintJob, job)
	save(true, []string{model.MCPBatchResult})
	BindMCPJob(ctx, s, ValidationTask, job)
	BindMCPJob(t.Context(), s, FingerprintJob, job)
	BindMCPJob(context.WithValue(ctx, middleware.RoleKey, model.RoleUser), s, FingerprintJob, job)
	BindMCPJob(context.WithValue(ctx, middleware.RoleKey, model.RoleAdmin), s, FingerprintJob, job)
	BindMCPJob(context.WithValue(ctx, middleware.TokenIdKey, other.Hex()), s, FingerprintJob, job)
	for _, id := range []string{"", "bad", uuid.Nil.String(), strings.ToUpper(job), " " + job, strings.ReplaceAll(job, "-", "")} {
		BindMCPJob(ctx, s, FingerprintJob, id)
	}
	require.Empty(t, cache.Keys())

	require.True(t, BindMCPJob(ctx, s, FingerprintJob, job))
	require.Equal(t, []string{jobOwnerPrefix + job}, cache.Keys())
	require.Equal(t, 24*time.Hour, cache.TTL(jobOwnerPrefix+job))
	assertOwner(owner, 0, FingerprintJob, true)
	assertOwner(other, 0, FingerprintJob, false)
	assertOwner(owner, 1, FingerprintJob, false)
	assertOwner(owner, -1, FingerprintJob, false)
	assertOwner(owner, 0, ValidationTask, false)
	assertOwner(owner, 0, ValidationBatch, false)
	assertOwner(owner, 0, "other", false)

	cache.FastForward(time.Hour)
	require.False(t, BindMCPJob(context.WithValue(ctx, middleware.UserIdKey, other.Hex()), s, FingerprintJob, job))
	require.False(t, BindMCPJob(ctx, s, FingerprintJob, job))
	assertOwner(owner, 0, FingerprintJob, true)
	require.Equal(t, 23*time.Hour, cache.TTL(jobOwnerPrefix+job))
	cache.FastForward(23 * time.Hour)
	assertOwner(owner, 0, FingerprintJob, false)
	s.RoleModel = model.NewRoleModel(s.MongoDB)
	require.NoError(t, s.RoleModel.Insert(ctx, &model.Role{Name: model.RoleAdmin, IsSuperadmin: true,
		MenuPaths: []string{"/settings-mcp", "/fingerprint"}}))
	admin := context.WithValue(ctx, middleware.RoleKey, model.RoleAdmin)
	save(true, model.MCPJobTools())
	require.False(t, BindMCPJob(admin, s, ValidationTask, job))
	assertOwner(owner, 0, ValidationTask, false)
	require.True(t, BindMCPJob(admin, s, FingerprintJob, job))
	assertOwner(owner, 0, FingerprintJob, true)
	cache.SetError("ERR private-data")
	require.False(t, BindMCPJob(ctx, s, FingerprintJob, uuid.NewString()))
	ok, err := OwnsMCPJob(ctx, client, owner, 0, FingerprintJob, job)
	require.Error(t, err)
	require.False(t, ok)
}

// Test-only export for a real bridge/ARTEX round trip from package logic_test.
// Insert process-local state directly, with no queue, worker or network target.
func SeedMCPBatchForTest(t *testing.T, task, status string, total, done int64) {
	t.Helper()
	state := &fingerprintBatchTaskState{
		TaskId: task, Status: status, Total: total, Completed: done, Matched: 1,
		Url: "https://target.example.test", ErrMsg: "request failed",
		Results: []types.MatchedFingerprintInfo{{Id: "fp-1", Name: "Example Product", IsBuiltin: true, MatchedConditions: "title == Example"}},
	}
	fingerprintBatchTasks.Store(task, state)
	t.Cleanup(func() { fingerprintBatchTasks.Delete(task) })
}

// The readbacks return the native console payloads unchanged: the target,
// matched counts, every matched fingerprint and the failure reason.
func TestMCPBatchNativeRead(t *testing.T) {
	ctx := t.Context()
	id := uuid.NewString()
	for _, status := range []string{"running", "stopping", "stopped", "failed", "completed"} {
		SeedMCPBatchForTest(t, id, status, 7, 4)
		msg := ""
		if status == "failed" {
			msg = "request failed"
		}
		progress, err := ReadMCPBatchProgress(ctx, &svc.ServiceContext{}, id)
		require.NoError(t, err)
		require.Equal(t, &types.FingerprintBatchProgressResp{TaskId: id, Status: status, Total: 7, Completed: 4,
			Matched: 1, Url: "https://target.example.test", Msg: msg}, progress)
		result, err := ReadMCPBatchResult(ctx, &svc.ServiceContext{}, id)
		require.NoError(t, err)
		require.Equal(t, &types.FingerprintBatchResultResp{TaskId: id, Status: status, Total: 7, Matched: 1,
			Url: "https://target.example.test", Msg: msg,
			Results: []types.MatchedFingerprintInfo{{Id: "fp-1", Name: "Example Product", IsBuiltin: true, MatchedConditions: "title == Example"}},
		}, result)
	}
	const missingJSON = `{"code":404,"msg":"任务不存在或已过期","taskId":"","status":"","total":0,"matched":0,"url":"","%s":%s}`
	for name, read := range map[string]func(context.Context, *svc.ServiceContext, string) (any, error){
		"progress": func(c context.Context, s *svc.ServiceContext, task string) (any, error) {
			return ReadMCPBatchProgress(c, s, task)
		},
		"result": func(c context.Context, s *svc.ServiceContext, task string) (any, error) {
			return ReadMCPBatchResult(c, s, task)
		},
	} {
		missing, err := read(ctx, &svc.ServiceContext{}, uuid.NewString())
		require.NoError(t, err, name)
		raw, err := json.Marshal(missing)
		require.NoError(t, err)
		extra := "completed"
		if name == "result" {
			extra = "results"
		}
		want := fmt.Sprintf(missingJSON, extra, "0")
		if name == "result" {
			want = fmt.Sprintf(missingJSON, extra, "null")
		}
		require.JSONEq(t, want, string(raw), name)
	}
}
