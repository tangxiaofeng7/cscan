package mcpbridge

import (
	"context"
	"errors"
	"testing"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestMCPJobBoundariesMongo(t *testing.T) {
	f := newInsightFixture(t)
	ctx := t.Context()
	queries := f.queries(t)
	for _, name := range model.MCPJobTools() {
		q := queries[name]
		f.call(t, name, q.input, true)
		for _, args := range []bson.M{
			{}, {"days": 7}, {"taskId": ""}, {"taskId": nil}, {"taskId": 1},
			{"taskId": privateSample}, {"taskId": uuid.Nil.String()}, {"taskId": uuid.NewString()},
			{"taskId": f.taskV, "batchId": ""}, {"taskId": f.taskV, "batchId": f.batchV},
			{"taskId": f.batchV}, {"batchId": f.taskV}, {"batchId": f.progress},
			{"taskId": f.progress, "projectId": f.org.Hex()}, {"taskId": f.progress, "owner": f.owner.Hex()},
		} {
			f.call(t, name, args, false)
		}
		var audit bson.M
		require.NoError(t, f.db.Collection("mcp_audit").FindOne(ctx, bson.M{"action": name, "outcome": "success"}).Decode(&audit))
		require.Empty(t, audit["org_ids"])
		raw, err := bson.MarshalExtJSON(audit, false, false)
		require.NoError(t, err)
		for _, id := range []string{f.progress, f.receipt, f.taskV, f.batchV} {
			require.NotContains(t, string(raw), id)
		}
	}
	validation := model.MCPValidationResult
	args := bson.M{"taskId": f.taskV}
	f.call(t, validation, bson.M{"taskId": f.progress}, false)
	for _, name := range []string{model.MCPBatchProgress, model.MCPBatchResult} {
		f.call(t, name, args, false)
	}
	require.Equal(t, "RUNNING", f.call(t, validation, args, true)["status"])
	// The verified owner receives the native "not found" receipt response.
	f.cache.Del("cscan:task:info:" + f.taskV)
	missing := f.call(t, validation, args, true)
	require.EqualValues(t, 500, missing["code"])
	require.Equal(t, "NOT_FOUND", missing["status"])
	require.NoError(t, f.cache.Set("cscan:task:status:"+f.taskV, privateSample))
	f.call(t, validation, args, false)
	require.NoError(t, f.cache.Set("cscan:task:status:"+f.taskV, `{"state":"FAILURE"}`))
	require.Equal(t, "FAILURE", f.call(t, validation, args, true)["status"])

	// Reassign the test key to another valid superadministrator with the
	// same organization grants. Discoverability never implies job ownership.
	other := primitive.NewObjectID()
	_, err := f.db.Collection(model.UserCollection).InsertOne(ctx, model.User{
		Id: other, Username: "another", Role: model.RoleSuperadmin, Status: model.StatusEnable,
	})
	require.NoError(t, err)
	setOwner := func(id primitive.ObjectID) {
		t.Helper()
		res, err := f.db.Collection("user_tokens").UpdateOne(ctx, bson.M{"token_hash": model.HashPAT(f.key)}, bson.M{"$set": bson.M{"user_id": id}})
		require.NoError(t, err)
		require.EqualValues(t, 1, res.ModifiedCount)
	}
	checkDenied := func() {
		t.Helper()
		for _, name := range model.MCPJobTools() {
			f.call(t, name, queries[name].input, false)
		}
	}
	setOwner(other)
	require.Contains(t, f.catalog(t), validation)
	checkDenied()
	setOwner(f.owner)
	f.cache.SetError("ERR " + privateSample)
	checkDenied()
	f.cache.SetError("")
	for _, name := range model.MCPJobTools() {
		f.call(t, name, queries[name].input, true)
	}
	f.cache.FastForward(24 * time.Hour)
	checkDenied()
}

func TestMCPJobInvalidState(t *testing.T) {
	ctx := context.WithValue(t.Context(), identityKey{}, identity{user: primitive.NewObjectID()})
	secret := errors.New(privateSample)
	id := uuid.NewString()
	input := jobInput{TaskID: id}
	source := personalSource{owns: func(context.Context, identity, logic.MCPJobKind, string) (bool, error) { return true, nil }}
	target := batchTarget
	for _, batch := range []*types.FingerprintBatchProgressResp{
		{TaskId: uuid.NewString(), Status: "completed", Total: 4},
		{TaskId: id, Status: privateSample, Total: 4},
		{TaskId: id, Status: "running", Total: -1},
		{TaskId: id, Status: "running", Completed: -1},
		{TaskId: id, Status: "running", Matched: -1},
	} {
		source.progress = func(context.Context, string) (*types.FingerprintBatchProgressResp, error) { return batch, nil }
		state, orgs, err := source.readProgress()(ctx, input)
		require.ErrorIs(t, err, denied)
		require.Empty(t, orgs)
		require.Empty(t, state)
	}
	for _, batch := range []*types.FingerprintBatchResultResp{
		{TaskId: uuid.NewString(), Status: "completed", Total: 4, Url: target},
		{TaskId: id, Status: privateSample, Total: 4, Url: target},
		{TaskId: id, Status: "completed", Total: 4, Matched: -1, Url: target},
	} {
		source.result = func(context.Context, string) (*types.FingerprintBatchResultResp, error) { return batch, nil }
		state, orgs, err := source.readResult()(ctx, input)
		require.ErrorIs(t, err, denied)
		require.Empty(t, orgs)
		require.Empty(t, state)
	}
	for _, receipt := range []*types.PocValidationResultQueryResp{
		{Status: privateSample}, {Status: "SUCCESS", CompletedCount: 2, TotalCount: 1}, {Status: "RUNNING", CompletedCount: -1},
	} {
		source.validation = func(context.Context, string, string) (*types.PocValidationResultQueryResp, error) {
			return receipt, nil
		}
		state, orgs, err := source.readValidation(ctx, input)
		require.ErrorIs(t, err, denied)
		require.Empty(t, orgs)
		require.Empty(t, state)
	}
	// A native business response (expired job, missing receipt) reaches the
	// verified owner unchanged instead of an opaque denial.
	missing := &types.FingerprintBatchResultResp{Code: 404, Msg: "任务不存在或已过期"}
	source.result = func(context.Context, string) (*types.FingerprintBatchResultResp, error) { return missing, nil }
	state, orgs, err := source.readResult()(ctx, input)
	require.NoError(t, err)
	require.Empty(t, orgs)
	require.Equal(t, jobResult[*types.FingerprintBatchResultResp]{Scope: "owner", Data: missing}, state)
	notFound := &types.PocValidationResultQueryResp{Code: 500, Msg: "未找到验证结果", Status: "NOT_FOUND"}
	source.validation = func(context.Context, string, string) (*types.PocValidationResultQueryResp, error) {
		return notFound, nil
	}
	validation, orgs, err := source.readValidation(ctx, input)
	require.NoError(t, err)
	require.Empty(t, orgs)
	require.Equal(t, jobResult[*types.PocValidationResultQueryResp]{Scope: "owner", Data: notFound}, validation)

	source.owns = func(context.Context, identity, logic.MCPJobKind, string) (bool, error) { return false, secret }
	source.progress, source.result, source.validation = nil, nil, nil // No read before the ownership check.
	_, _, err = source.readProgress()(ctx, input)
	require.ErrorIs(t, err, unavailable)
	_, _, err = source.readResult()(ctx, input)
	require.ErrorIs(t, err, unavailable)
	_, _, err = source.readValidation(ctx, input)
	require.ErrorIs(t, err, unavailable)
}

func TestMCPReconInput(t *testing.T) {
	ctx := context.WithValue(t.Context(), identityKey{}, identity{user: primitive.NewObjectID()})
	secret := errors.New(privateSample)
	source := personalSource{}
	// The console defaults apply when the caller omits paging.
	var req *types.OnlineSearchReq
	source.search = func(_ context.Context, in *types.OnlineSearchReq) (*types.OnlineSearchResp, error) {
		req = in
		return &types.OnlineSearchResp{Code: 403, Msg: "Quake API 配额已用尽，无法获取更多数据"}, nil
	}
	found, orgs, err := source.readSearch(ctx, searchInput{Platform: "quake", Query: "domain=\"example.test\""})
	require.NoError(t, err)
	require.Empty(t, orgs)
	require.Equal(t, jobResult[*types.OnlineSearchResp]{Scope: "owner", Data: &types.OnlineSearchResp{Code: 403, Msg: "Quake API 配额已用尽，无法获取更多数据"}}, found)
	require.Equal(t, &types.OnlineSearchReq{Platform: "quake", Query: "domain=\"example.test\"", Page: 1, PageSize: 50}, req)
	source.readSearch(ctx, searchInput{Platform: "fofa", Query: "x", Page: -3, PageSize: 500})
	require.Equal(t, &types.OnlineSearchReq{Platform: "fofa", Query: "x", Page: 1, PageSize: 100}, req)
	for _, in := range []searchInput{{Platform: "shodan", Query: "x"}, {Platform: "fofa"}, {Platform: "", Query: "x"}} {
		_, _, err := source.readSearch(ctx, in)
		require.ErrorIs(t, err, denied)
	}
	source.search = nil
	_, _, err = source.readSearch(ctx, searchInput{Platform: "fofa", Query: "x"})
	require.ErrorIs(t, err, denied)
	source.search = func(context.Context, *types.OnlineSearchReq) (*types.OnlineSearchResp, error) { return nil, secret }
	_, _, err = source.readSearch(ctx, searchInput{Platform: "fofa", Query: "x"})
	require.ErrorIs(t, err, unavailable)

	var preview *types.ChunkPreviewReq
	source.preview = func(_ context.Context, in *types.ChunkPreviewReq) (*types.ChunkPreviewResp, error) {
		preview = in
		return &types.ChunkPreviewResp{Code: 400, Msg: "目标不能为空"}, nil
	}
	plan, orgs, err := source.readPreview(ctx, previewInput{Target: "1.1.1.1", Config: map[string]any{"pocscan": map[string]any{"enable": true}}, MaxTargetsPerChunk: 40})
	require.NoError(t, err)
	require.Empty(t, orgs)
	require.Equal(t, jobResult[*types.ChunkPreviewResp]{Scope: "owner", Data: &types.ChunkPreviewResp{Code: 400, Msg: "目标不能为空"}}, plan)
	require.Equal(t, &types.ChunkPreviewReq{Target: "1.1.1.1", Config: `{"pocscan":{"enable":true}}`, MaxTargetsPerChunk: 40}, preview)
	for _, in := range []previewInput{{}, {Target: "1.1.1.1", MinChunkSize: -1}} {
		_, _, err := source.readPreview(ctx, in)
		require.ErrorIs(t, err, denied)
	}
}
