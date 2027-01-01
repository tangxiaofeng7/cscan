package logic_test

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/mcpbridge"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/alicebob/miniredis/v2"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type jobFixture struct {
	s                *svc.ServiceContext
	owner            primitive.ObjectID
	task, check, key string
}

// Use the production grant issuer, handler, in-process batch store, receipt
// decoder, chunk planner and search configuration lookup. The only inputs are
// inert test states; no third-party platform is configured or contacted.
func newJobFixture(t *testing.T, redisAddr string) jobFixture {
	t.Helper()
	db := testdb.Open(t)
	client := redis.NewClient(&redis.Options{Addr: redisAddr})
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.Ping(t.Context()).Err())
	s := &svc.ServiceContext{
		MongoDB: db, RedisClient: client, UserTokenModel: model.NewUserTokenModel(db), UserModel: model.NewUserModel(db),
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	owner := model.User{Id: primitive.NewObjectID(), Role: model.RoleSuperadmin, Username: "issuer", Status: model.StatusEnable}
	ctx = context.WithValue(ctx, middleware.UserIdKey, owner.Id.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, owner.Role)
	_, err := db.Collection(model.UserCollection).InsertOne(ctx, owner)
	require.NoError(t, err)
	req := &types.UserTokenCreateReq{Kind: "mcp", Name: "ARTEX personal tools", ExpiresType: "custom",
		ExpiresAt: time.Now().Add(time.Hour).Unix(), MCPTools: model.MCPPersonalTools()}
	for range 2 {
		id := primitive.NewObjectID()
		_, err = db.Collection("organization").InsertOne(ctx, model.Organization{Id: id, Name: id.Hex(), Status: model.StatusEnable})
		require.NoError(t, err)
		req.OrgIDs = append(req.OrgIDs, id.Hex())
	}
	_, err = model.SaveMCPConfig(ctx, db, model.MCPConfig{Enabled: true, AllowedTools: req.MCPTools}, owner.Id.Hex())
	require.NoError(t, err)
	profile := logic.NewUserProfileLogic(ctx, s)
	preview, err := profile.MCPTokenGrant(req, true, false)
	require.NoError(t, err)
	review, ok := preview.(*logic.MCPTokenPreview)
	require.True(t, ok)
	require.Len(t, review.Organizations, 2)
	require.False(t, review.PlatformSummary)
	req.ReviewedRevision = &review.Revision
	issued, err := profile.MCPTokenGrant(req, false, false)
	require.NoError(t, err)
	key, ok := issued.(*types.UserTokenCreateResp)
	require.True(t, ok && key.Code == 0 && key.Token != "")
	require.ElementsMatch(t, req.MCPTools, key.MCPTools)

	task, check := uuid.NewString(), uuid.NewString()
	logic.SeedMCPBatchForTest(t, task, "running", 8, 3)
	logic.BindMCPJob(ctx, s, logic.FingerprintJob, task)
	logic.BindMCPJob(ctx, s, logic.ValidationTask, check)
	require.NoError(t, client.Set(ctx, "cscan:task:info:"+check, "private-data", time.Hour).Err())
	return jobFixture{s: s, owner: owner.Id, task: task, check: check, key: key.Token}
}

func (f jobFixture) complete(t *testing.T) {
	t.Helper()
	logic.SeedMCPBatchForTest(t, f.task, "completed", 8, 8)
	raw, err := json.Marshal(bson.M{"state": "COMPLETED", "result": `{"results":[{"matched":true,"pocName":"example-rule","severity":"high","details":"title matched"}]}`})
	require.NoError(t, err)
	require.NoError(t, f.s.RedisClient.Set(t.Context(), "cscan:task:status:"+f.check, raw, time.Hour).Err())
}

func (f jobFixture) revoke(t *testing.T) {
	t.Helper()
	update, err := f.s.MongoDB.Collection("user_tokens").UpdateOne(t.Context(), bson.M{"user_id": f.owner}, bson.M{"$set": bson.M{"status": model.StatusDisable}})
	require.NoError(t, err)
	require.EqualValues(t, 1, update.ModifiedCount)
}

func TestMCPNativeJobsARTEXTLS(t *testing.T) {
	executable := os.Getenv("CSCAN_TEST_ARTEX_ADAPTER")
	if executable == "" {
		t.Skip("requires the local ARTEX acceptance client")
	}
	require.True(t, filepath.IsAbs(executable))
	f := newJobFixture(t, miniredis.RunT(t).Addr())
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	task, check := f.task, f.check
	const target = "https://target.example.test"
	fingerprint := bson.M{"id": "fp-1", "name": "Example Product", "isBuiltin": true, "isActive": false, "matchedConditions": "title == Example"}
	previewArgs := bson.M{"target": "192.0.2.0/29\n198.51.100.1"}
	native, err := logic.NewChunkPreviewLogic(t.Context(), f.s).ChunkPreview(&types.ChunkPreviewReq{Target: previewArgs["target"].(string)})
	require.NoError(t, err)
	previewBody, err := json.Marshal(native)
	require.NoError(t, err)
	var previewWant bson.M
	require.NoError(t, json.Unmarshal(previewBody, &previewWant))

	endpoint, stopMCP := mcpbridge.New(f.s)
	t.Cleanup(stopMCP)
	server := httptest.NewTLSServer(endpoint)
	defer server.Close()
	cmd := exec.CommandContext(ctx, executable)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	require.NoError(t, err)
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	defer func() {
		_ = in.Close()
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	}()
	writer, reader := json.NewEncoder(in), json.NewDecoder(out)
	require.NoError(t, writer.Encode(bson.M{
		"URL": server.URL + "/api/mcp", "Key": f.key, "Root": server.Certificate().Raw,
		"Calls": bson.M{
			model.MCPBatchProgress:    bson.M{"taskId": task},
			model.MCPBatchResult:      bson.M{"taskId": task},
			model.MCPValidationResult: bson.M{"taskId": check},
			model.MCPSearch:           bson.M{"platform": "fofa", "query": "domain=\"example.test\""},
			model.MCPChunkPreview:     previewArgs,
		},
	}))
	read := func(status string, done int, validation string, count int) {
		t.Helper()
		rule := []bson.M{{"pocId": "", "pocName": "example-rule", "templateId": "", "severity": "high", "matched": true,
			"matchedUrl": "", "details": "title matched", "output": "", "pocType": "", "tags": nil}}
		message := "查询成功"
		if count == 0 {
			rule, message = nil, "任务执行中"
		}
		want := map[string]bson.M{
			model.MCPBatchProgress: {"code": 0, "msg": "", "taskId": task, "status": status, "total": 8, "completed": done, "matched": 1, "url": target},
			model.MCPBatchResult:   {"code": 0, "msg": "", "taskId": task, "status": status, "total": 8, "matched": 1, "url": target, "results": []bson.M{fingerprint}},
			model.MCPValidationResult: {"code": 0, "msg": message, "status": validation, "completedCount": count, "totalCount": count,
				"results": rule, "createTime": "", "updateTime": ""},
			model.MCPSearch:       {"code": 404, "msg": "没有已启用的平台配置", "total": 0, "list": nil},
			model.MCPChunkPreview: previewWant,
		}
		for range len(want) {
			var row struct {
				Name string
				Data json.RawMessage
			}
			require.NoError(t, reader.Decode(&row))
			require.Contains(t, want, row.Name)
			raw, err := json.Marshal(bson.M{"scope": "owner", "data": want[row.Name]})
			require.NoError(t, err)
			require.JSONEq(t, string(raw), string(row.Data), row.Name)
			delete(want, row.Name)
		}
		require.Empty(t, want)
		t.Logf("ARTEX native reads: progress=%d/8 result=%s validation=%s completed=%d search=no platform config preview=%v targets",
			done, status, validation, count, previewWant["totalTargets"])
	}
	read("running", 3, "RUNNING", 0)
	f.complete(t)
	require.NoError(t, writer.Encode("repeat"))
	read("completed", 8, "SUCCESS", 1)

	f.revoke(t)
	require.NoError(t, writer.Encode("disabled"))
	var event string
	require.NoError(t, reader.Decode(&event))
	require.Equal(t, "revoked", event)
	require.NoError(t, cmd.Wait())
	t.Log("ARTEX cached personal tools and discovery rejected after revocation")
}
