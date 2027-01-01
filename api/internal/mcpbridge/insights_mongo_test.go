package mcpbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"cscan/api/internal/logic"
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
	"go.mongodb.org/mongo-driver/mongo"
)

const privateSample = "NEVER-RETURN-THIS-SAMPLE"
const surfaceSample = "original surface value"
const fixtureUUID = "82c00fd5-aa83-4d4b-9fcb-10afc6951876"
const batchTarget = "https://target.example.test"

type insightFixture struct {
	db  *mongo.Database
	key string
	now time.Time
	rpc func(*testing.T, string, bson.M, int) bson.M

	service                          *service
	svcCtx                           *svc.ServiceContext
	cache                            *miniredis.Miniredis
	progress, receipt, taskV, batchV string

	owner, org, empty, other             primitive.ObjectID
	task, otherTask, asset, foreignAsset primitive.ObjectID
	first, second, foreignVersion        primitive.ObjectID
	report, foreignReport                primitive.ObjectID
	schedule, foreignSchedule            primitive.ObjectID
	cert, remedy, directory, script      primitive.ObjectID
	preset, standard                     primitive.ObjectID
}

func newInsightFixture(t *testing.T) *insightFixture {
	t.Helper()
	ctx := t.Context()
	db := testdb.Open(t)
	id := primitive.NewObjectID
	f := &insightFixture{db: db, owner: id(), org: id(), empty: id(), other: id(), task: id(), otherTask: id(),
		asset: id(), foreignAsset: id(), first: id(), second: id(), foreignVersion: id(), report: id(), foreignReport: id(),
		foreignSchedule: id(), schedule: id(), cert: id(), remedy: id(), directory: id(), script: id(), preset: id(), standard: id(),
		now: time.Now().UTC().Add(-time.Minute).Truncate(time.Second)}
	insert := func(collection string, rows ...any) {
		t.Helper()
		_, err := db.Collection(collection).InsertMany(ctx, rows)
		require.NoError(t, err)
	}
	insert(model.UserCollection, model.User{Id: f.owner, Username: "reviewer", Role: model.RoleSuperadmin, Status: model.StatusEnable})
	for _, oid := range []primitive.ObjectID{f.org, f.empty, f.other} {
		insert("organization", model.Organization{Id: oid, Name: oid.Hex(), Status: model.StatusEnable, BusinessApps: []string{"$cost"}})
	}
	cfg, err := model.SaveMCPConfig(ctx, db, model.MCPConfig{Enabled: true, AllowedTools: model.MCPTools()}, f.owner.Hex())
	require.NoError(t, err)
	key, err := model.GenerateMCPKey()
	require.NoError(t, err)
	f.key = key
	insert("user_tokens", model.UserToken{Id: id(), UserId: f.owner, Name: "acceptance", Status: model.StatusEnable,
		Scopes: []string{model.MCPScope}, MCPOrgIDs: []string{f.org.Hex(), f.empty.Hex()},
		TokenHash: model.HashPAT(key), Prefix: model.PATPrefixOf(key),
		MCPGrant: &model.MCPGrant{Version: model.MCPGrantVersion, Tools: cfg.AllowedTools, Revision: cfg.Revision, Platform: true}})
	f.cache = miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: f.cache.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	s := &svc.ServiceContext{MongoDB: db, RedisClient: client, UserTokenModel: model.NewUserTokenModel(db), UserModel: model.NewUserModel(db)}
	f.svcCtx = s
	f.service = newService(s)
	f.progress, f.receipt, f.taskV, f.batchV = uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	creator := context.WithValue(ctx, middleware.UserIdKey, f.owner.Hex())
	creator = context.WithValue(creator, middleware.RoleKey, model.RoleSuperadmin)
	logic.BindMCPJob(creator, s, logic.FingerprintJob, f.progress)
	logic.BindMCPJob(creator, s, logic.FingerprintJob, f.receipt)
	logic.BindMCPJob(creator, s, logic.ValidationTask, f.taskV)
	logic.BindMCPJob(creator, s, logic.ValidationBatch, f.batchV)
	require.NoError(t, f.cache.Set("cscan:task:info:"+f.taskV, privateSample))
	data, err := json.Marshal(bson.M{"state": "COMPLETED", "result": `{"totalCount":2,"results":[{"matched":true,"pocName":"example-rule","severity":"high","details":"title matched"},{"matched":true,"error":"worker timeout"}]}`})
	require.NoError(t, err)
	require.NoError(t, f.cache.Set("cscan:task:status:"+f.batchV, string(data)))
	// The native in-process batch store and the third-party search are
	// exercised in logic tests and the ARTEX lab. Stub only the post-authorization
	// reads here. No jobs are started and no external service is contacted.
	f.service.personal.progress = func(_ context.Context, id string) (*types.FingerprintBatchProgressResp, error) {
		if id != f.progress {
			return nil, nil
		}
		return &types.FingerprintBatchProgressResp{TaskId: id, Status: "running", Total: 8, Completed: 3, Matched: 1, Url: batchTarget}, nil
	}
	f.service.personal.result = func(_ context.Context, id string) (*types.FingerprintBatchResultResp, error) {
		if id != f.receipt {
			return &types.FingerprintBatchResultResp{Code: 404, Msg: "任务不存在或已过期"}, nil
		}
		return &types.FingerprintBatchResultResp{TaskId: id, Status: "completed", Total: 12, Matched: 2, Url: batchTarget,
			Results: []types.MatchedFingerprintInfo{{Id: "fp-1", Name: "Example Product", IsBuiltin: true, MatchedConditions: "title == Example"},
				{Id: "fp-2", Name: "Example Active", IsActive: true, MatchedConditions: "/example responded 200"}}}, nil
	}
	f.service.personal.search = func(_ context.Context, req *types.OnlineSearchReq) (*types.OnlineSearchResp, error) {
		return &types.OnlineSearchResp{Code: 0, Msg: "success", Total: 2, List: []types.OnlineSearchResult{
			{Host: "search-result.example.test", IP: "198.51.100.9", Port: 443, Protocol: "https", Title: "Example"},
			{Host: "second.example.test", IP: "198.51.100.10", Port: 80, Protocol: "http"}}}, nil
	}
	handler, stopMCP := f.service.endpoint()
	t.Cleanup(stopMCP)
	f.rpc = func(t *testing.T, method string, params bson.M, want int) bson.M {
		t.Helper()
		body, err := json.Marshal(bson.M{"id": 1, "jsonrpc": "2.0", "method": method, "params": params})
		require.NoError(t, err)
		r := httptest.NewRequest("POST", "/api/mcp", bytes.NewReader(body))
		r.Header.Set("X-API-Key", f.key)
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("MCP-Protocol-Version", "2025-06-18")
		w := httptest.NewRecorder()
		handler(w, r)
		require.Equal(t, want, w.Code)
		require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		for _, marker := range []string{privateSample, "192.0.2.1", f.other.Hex(), f.foreignAsset.Hex(), f.foreignReport.Hex()} {
			require.NotContains(t, w.Body.String(), marker)
		}
		var response bson.M
		if want == 200 {
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		}
		name, _ := params["name"].(string)
		result, _ := response["result"].(map[string]any)
		if method != "tools/call" || !slices.Contains(surfaceTools, name) || result["structuredContent"] == nil || result["isError"] == true {
			require.NotContains(t, w.Body.String(), surfaceSample)
			require.NotContains(t, w.Body.String(), "a.example.org")
		}
		return response
	}
	org, other, task, now := f.org.Hex(), f.other.Hex(), f.task.Hex(), f.now
	insert("maintask",
		bson.M{"_id": f.task, "org_id": org, "task_id": fixtureUUID, "status": "CREATED", "progress": 25,
			"sub_task_count": 4, "sub_task_done": 1, "batch_count": 2, "target": privateSample, "create_time": now, "update_time": now},
		bson.M{"_id": f.otherTask, "org_id": other, "status": "SUCCESS"},
		bson.M{"org_id": bson.A{org, other}, "status": "STOPPED"})
	insert("asset",
		bson.M{"_id": f.asset, "org_id": org, "host": "a.example.org", "port": 443, "source": "import",
			"business_app": "$cost", "business_task_id": task, "status": "200", "is_http": true, "icon_hash": surfaceSample, "screenshot": surfaceSample,
			"labels": bson.A{surfaceSample}, "app": bson.A{surfaceSample, surfaceSample}, "create_time": now, "update_time": now},
		bson.M{"org_id": org, "host": "b.example.org", "port": 443, "source": "import", "business_app": "unregistered",
			"first_seen_time": now.AddDate(-1, 0, 0), "create_time": now, "update_time": now},
		bson.M{"_id": f.foreignAsset, "org_id": other, "host": "a.example.org", "source": "import", "icon_hash": privateSample},
		bson.M{"org_id": bson.A{org, other}, "host": "192.0.2.1", "source": "import"})
	insert("asset_target_meta",
		bson.M{"registration": bson.M{"responsible_person": privateSample}},
		bson.M{"registration": bson.M{"asset_affiliation": " "}},
		bson.M{"archived": true, "registration": bson.M{"asset_affiliation": privateSample}})
	insert("asset_history",
		bson.M{"_id": f.first, "org_id": org, "assetId": f.asset.Hex(), "labels": bson.A{privateSample}, "create_time": now},
		bson.M{"_id": f.second, "org_id": org, "assetId": f.asset.Hex(), "changes": bson.A{privateSample}, "create_time": now},
		bson.M{"_id": f.foreignVersion, "org_id": other, "assetId": f.asset.Hex(), "labels": bson.A{privateSample}})
	insert("scan_diff", bson.M{"task_id": task, "diff_type": "asset", "change_type": "added", "target_key": privateSample},
		bson.M{"task_id": fixtureUUID + "-1", "diff_type": "vul", "change_type": "resolved", "summary": privateSample},
		bson.M{"task_id": task, "org_id": other, "change_type": "added"})
	insert("worker_log", bson.M{"task_id": fixtureUUID, "level": "INFO", "message": privateSample},
		bson.M{"task_id": task + "-22", "level": "warn"}, bson.M{"task_id": task + "-22x", "level": "fatal"},
		bson.M{"task_id": bson.A{task}, "level": "ERROR"})
	insert("cron_task", bson.M{"_id": f.schedule, "org_id": org, "schedule_type": "once", "status": "disable", "target": privateSample, "next_run_time": privateSample},
		bson.M{"_id": f.foreignSchedule, "org_id": other}, bson.M{"org_id": bson.A{org, other}})
	cert := func(record primitive.ObjectID, tid, host string, days, updated int) bson.M {
		return bson.M{"_id": record, "task_id": tid, "host": host, "port": 443, "subject": privateSample,
			"not_before": now.AddDate(0, 0, -30), "not_after": now.AddDate(0, 0, days), "update_time": now.Add(time.Duration(updated) * time.Second)}
	}
	insert("cert", cert(f.cert, task, "a.example.org", -2, -1), cert(id(), fixtureUUID, "A.example.org", 40, 0),
		cert(id(), task, "b.example.org", 4, 0), cert(id(), task, "c.example.org", -1, 0),
		cert(id(), f.otherTask.Hex(), "c.example.org", 40, 1))
	insert("vul", bson.M{"_id": f.remedy, "task_id": task, "host": "a.example.org", "port": 443, "status": "fixed", "fixed_at": now, "evidence": privateSample},
		bson.M{"task_id": fixtureUUID + "-4"}, bson.M{"task_id": task, "org_id": bson.A{org, other}, "status": "ignored"},
		bson.M{"task_id": task, "org_id": other, "host": "a.example.org", "port": 443},
		bson.M{"task_id": f.otherTask.Hex(), "host": "a.example.org", "port": 443})
	for name, oid := range map[string]primitive.ObjectID{"dirscan_result": f.directory, "jsfinder": f.script} {
		row := bson.M{"_id": oid, "main_task_id": task, "update_time": now, "response": surfaceSample}
		if name == "jsfinder" {
			row["tags"] = bson.A{"high-risk", surfaceSample}
			row["extracted_results"] = bson.A{surfaceSample}
		}
		insert(name, row, bson.M{"main_task_id": f.otherTask.Hex(), "url": privateSample}, bson.M{"main_task_id": task, "org_id": other, "url": privateSample})
	}
	report := func(record, owner primitive.ObjectID) bson.M {
		return bson.M{"_id": record, "metadata": model.ReportVersion{ID: record, Owner: owner.Hex(), Kind: "task",
			TaskID: task, TaskName: privateSample, Source: "current", AssetCount: 2, GeneratedAt: now.Format(time.DateTime)}}
	}
	insert("report_versions.files", report(f.report, f.owner), report(f.foreignReport, id()))
	for _, k := range []string{"registration_config", "high_risk_filter_config"} {
		insert("system_config", bson.M{"key": k, "config": bson.M{"enabled": true, "value": privateSample}})
	}
	for _, collection := range []string{"dirscan_dict", "weakpass_dict", "subdomain_dict", "custom_poc", "tag_mapping",
		"fingerprint", "active_fingerprint", "http_service_mapping", "task_profile", "http_service_config", "jsfinder_config",
		"blacklist_config", "api_config", "subfinder_provider", "notify_config"} {
		insert(collection, bson.M{"status": "enable", "enabled": true, "name": privateSample, "config": privateSample,
			"platform": "ai", "category": privateSample, "protocol": privateSample, "content": privateSample})
	}
	insert("scan_template", bson.M{"_id": f.preset, "category": privateSample, "config": privateSample, "is_builtin": true, "create_time": now})
	insert("nuclei_template", bson.M{"_id": f.standard, "category": privateSample, "content": privateSample, "enabled": true, "update_time": now})
	return f
}

func (f *insightFixture) call(t *testing.T, tool string, args bson.M, allowed bool) map[string]any {
	t.Helper()
	r := f.rpc(t, "tools/call", bson.M{"name": tool, "arguments": args}, 200)
	result, _ := r["result"].(map[string]any)
	if !allowed {
		require.True(t, r["error"] != nil || result["isError"] == true, "unexpected access: %s", tool)
		require.Empty(t, result["structuredContent"])
		return nil
	}
	require.Nil(t, r["error"], "%s %v", tool, r["error"])
	require.NotEqual(t, true, result["isError"], "%s %v", tool, result["content"])
	content, ok := result["structuredContent"].(map[string]any)
	require.True(t, ok, tool)
	if model.HasPlatformSummary([]string{tool}) {
		require.Equal(t, "platform", content["scope"])
		content = content["data"].(map[string]any)
	} else if model.IsPersonalTool(tool) {
		require.Equal(t, "owner", content["scope"])
		require.Len(t, content, 2)
		content = content["data"].(map[string]any)
	}
	return content
}

func (f *insightFixture) catalog(t *testing.T) map[string]map[string]any {
	t.Helper()
	r := f.rpc(t, "tools/list", bson.M{}, 200)
	result := r["result"].(map[string]any)
	require.Empty(t, result["nextCursor"])
	tools := map[string]map[string]any{}
	for _, raw := range result["tools"].([]any) {
		tool := raw.(map[string]any)
		name := tool["name"].(string)
		require.NotContains(t, tools, name)
		require.Equal(t, true, tool["annotations"].(map[string]any)["readOnlyHint"])
		require.NotEmpty(t, tool["outputSchema"], name)
		tools[name] = tool["inputSchema"].(map[string]any)
	}
	return tools
}

func TestMCPInsightCatalogMongo(t *testing.T) {
	f := newInsightFixture(t)
	schemas := f.catalog(t)
	owner := &model.Role{Name: model.RoleSuperadmin}
	require.ElementsMatch(t, middleware.MCPAllowedTools(owner, model.MCPTools(), InventoryTransportAvailable()), slices.Collect(maps.Keys(schemas)))
	for tool := range middleware.MCPReadPolicies() {
		require.Contains(t, schemas, tool)
		schema := schemas[tool]
		require.Equal(t, false, schema["additionalProperties"], tool)
		if slices.Contains(model.MCPJobTools(), tool) {
			props := schema["properties"].(map[string]any)
			require.Contains(t, props, "taskId")
			require.Equal(t, tool == model.MCPValidationResult, props["batchId"] != nil)
			require.NotContains(t, props, "projectId")
			require.EqualValues(t, 1, schema["maxProperties"])
			require.EqualValues(t, 1, schema["minProperties"])
		} else if slices.Contains(model.MCPReconTools(), tool) {
			props := schema["properties"].(map[string]any)
			require.Equal(t, false, schema["additionalProperties"], tool)
			require.NotContains(t, props, "projectId", tool)
			require.NotContains(t, props, "taskId", tool)
			if tool == model.MCPSearch {
				require.ElementsMatch(t, []string{"platform", "query", "page", "pageSize"}, slices.Collect(maps.Keys(props)))
				require.ElementsMatch(t, []string{"platform", "query"}, schema["required"])
				require.Equal(t, []any{"fofa", "hunter", "quake"}, props["platform"].(map[string]any)["enum"])
				require.EqualValues(t, 100, props["pageSize"].(map[string]any)["maximum"])
			} else {
				require.ElementsMatch(t, []string{"target", "config", "maxTargetsPerChunk", "minChunkSize", "maxChunkSize"}, slices.Collect(maps.Keys(props)))
				require.Equal(t, []any{"target"}, schema["required"])
				require.Equal(t, "object", props["config"].(map[string]any)["type"])
			}
		} else if !model.HasPlatformSummary([]string{tool}) {
			require.Contains(t, schema["required"], "projectId", tool)
		}
	}
}

type insightCase struct{ input, expected bson.M }

func TestMCPInsightBoundariesMongo(t *testing.T) {
	f := newInsightFixture(t)
	project, task := f.org.Hex(), f.task.Hex()
	queries := f.queries(t)
	for _, tc := range []struct {
		tool   string
		change bson.M
	}{
		{"get_task_progress", bson.M{"projectId": f.empty.Hex()}},
		{"get_task_progress", bson.M{"taskId": fixtureUUID}},
		{"get_report_summary", bson.M{"versionId": f.foreignReport.Hex()}},
		{"get_schedule", bson.M{"scheduleId": f.foreignSchedule.Hex()}},
		{"list_asset_history", bson.M{"assetId": f.foreignAsset.Hex()}},
		{"compare_asset_versions", bson.M{"toVersion": f.foreignVersion.Hex()}},
		{"compare_asset_versions", bson.M{"toVersion": f.first.Hex()}},
		{"list_inventory_records", bson.M{"filter": "raw"}},
		{"get_asset_distribution", bson.M{"groupBy": "arbitrary"}},
		{"get_inventory_group", bson.M{"groupId": f.foreignAsset.Hex()}},
		{"list_change_events", bson.M{"change": "all"}},
		{"get_review_record", bson.M{"kind": "directory"}},
		{"list_review_records", bson.M{"kind": "organization"}},
		{"get_period_summary", bson.M{"start": "invalid"}},
		{"get_period_summary", bson.M{"start": "2023-12-31", "end": "2024-12-31"}},
		{"get_period_summary", bson.M{"start": "2026-01-02", "end": "2026-01-01"}},
		{"list_catalog_revisions", bson.M{"kind": "user_tokens"}},
		{"get_catalog_revision", bson.M{"kind": "preset"}},
		{"list_inventory_records", bson.M{"pageIndex": -1}},
		{"list_schedules", bson.M{"pageSize": 101}},
		{"list_report_versions", bson.M{"pageIndex": 10001}},
		{"get_inventory_quality", bson.M{"projectId": bson.A{project}}},
	} {
		args := maps.Clone(queries[tc.tool].input)
		maps.Copy(args, tc.change)
		f.call(t, tc.tool, args, false)
	}
	for _, name := range []string{"list_inventory_records", "list_inventory_groups", "list_schedules", "get_asset_distribution"} {
		args := maps.Clone(queries[name].input)
		args["projectId"] = f.empty.Hex()
		result := f.call(t, name, args, true)
		require.EqualValues(t, 0, result["total"])
		require.Equal(t, []any{}, result["list"])
	}
	for _, group := range []string{"ip", "site", "icon", "port", "application", "businessApp", "domain", "label", "status"} {
		data := f.call(t, "get_asset_distribution", bson.M{"projectId": project, "groupBy": group}, true)
		if group == "ip" {
			require.Zero(t, data["total"])
		} else {
			require.Positive(t, data["total"])
		}
	}
	for _, kind := range []string{"preset", "standard", "classification", "service", "dictionary"} {
		data := f.call(t, "list_catalog_revisions", bson.M{"kind": kind}, true)
		require.EqualValues(t, 1, data["total"])
	}
	for _, filter := range []string{"registered", "unregistered", "web"} {
		result := f.call(t, "list_inventory_records", bson.M{"projectId": project, "filter": filter}, true)
		require.EqualValues(t, 1, result["total"])
	}
	// Legacy exact and child references both fail closed during ambiguity.
	collection := f.db.Collection("maintask")
	for _, alias := range []string{fixtureUUID, fixtureUUID + "-1", task, task + "-2"} {
		_, err := collection.UpdateByID(t.Context(), f.otherTask, bson.M{"$set": bson.M{"task_id": alias}})
		require.NoError(t, err)
		f.call(t, "get_task_log_totals", queries["get_task_log_totals"].input, false)
	}
	_, err := collection.UpdateByID(t.Context(), f.task, bson.M{"$set": bson.M{"task_id": f.otherTask.Hex() + "-2"}})
	require.NoError(t, err)
	f.call(t, "get_task_log_totals", queries["get_task_log_totals"].input, false)
}

func TestMCPInsightInventoryScopeMongo(t *testing.T) {
	f := newInsightFixture(t)
	args := bson.M{"projectId": f.org.Hex(), "taskId": f.task.Hex(), "assetId": f.asset.Hex()}
	require.EqualValues(t, 1, f.call(t, "get_record_coverage", args, true)["remediation"])
	require.EqualValues(t, 2, f.call(t, "list_certificate_validity", args, true)["total"])
	require.EqualValues(t, 0, f.call(t, "get_certificate_alerts", args, true)["total"])
	for _, name := range []string{"get_record_coverage", "list_certificate_validity", "get_certificate_alerts"} {
		for _, id := range []any{nil, "", f.foreignAsset.Hex(), f.task.Hex(), "a.example.org"} {
			bad := maps.Clone(args)
			bad["assetId"] = id
			f.call(t, name, bad, false)
		}
	}
	update := func(change bson.M) {
		t.Helper()
		_, err := f.db.Collection("asset").UpdateByID(t.Context(), f.asset, change)
		require.NoError(t, err)
	}
	update(bson.M{"$set": bson.M{"business_task_id": "", "taskId": f.task.Hex()}})
	f.call(t, "get_record_coverage", args, false)
	update(bson.M{"$unset": bson.M{"business_task_id": ""}})
	require.EqualValues(t, 1, f.call(t, "get_record_coverage", args, true)["remediation"])
	update(bson.M{"$set": bson.M{"taskId": f.otherTask.Hex()}})
	f.call(t, "list_certificate_validity", args, false)
}

func TestMCPInsightRoleAndSnapshotMongo(t *testing.T) {
	f := newInsightFixture(t)
	ctx := t.Context()
	queries := f.queries(t)
	update := func(collection string, filter, fields bson.M) {
		t.Helper()
		res, err := f.db.Collection(collection).UpdateOne(ctx, filter, bson.M{"$set": fields})
		require.NoError(t, err)
		require.EqualValues(t, 1, res.MatchedCount)
	}
	require.Contains(t, f.catalog(t), "get_policy_status")
	require.NoError(t, model.NewRoleModel(f.db).Insert(ctx, &model.Role{Name: model.RoleAdmin,
		IsSuperadmin: true, MenuPaths: []string{"/settings-mcp", "/task", "/settings-notify", "/dashboard"}}))
	update(model.UserCollection, bson.M{"_id": f.owner}, bson.M{"role": model.RoleAdmin})
	catalog := f.catalog(t)
	require.Contains(t, catalog, "get_task_statistics")
	require.NotContains(t, catalog, "get_policy_status")
	require.NotContains(t, catalog, "get_notification_status")
	require.NotContains(t, catalog, "get_platform_health")
	require.NotContains(t, catalog, "get_inventory_quality")
	for _, tool := range model.MCPPersonalTools() {
		require.NotContains(t, catalog, tool)
		f.call(t, tool, queries[tool].input, false)
	}
	f.call(t, "get_policy_status", bson.M{}, false)
	// Search and preview follow their own menus, independently of the job tools.
	update("role", bson.M{"name": model.RoleAdmin}, bson.M{"menu_paths": []string{
		"/settings-mcp", "/task", "/task/create", "/space-engine/online-search", "/settings-notify", "/dashboard"}})
	catalog = f.catalog(t)
	for _, tool := range model.MCPReconTools() {
		require.Contains(t, catalog, tool)
		f.call(t, tool, queries[tool].input, true)
	}
	for _, tool := range model.MCPJobTools() {
		require.NotContains(t, catalog, tool)
		f.call(t, tool, queries[tool].input, false)
	}
	update(model.UserCollection, bson.M{"_id": f.owner}, bson.M{"role": model.RoleSuperadmin})
	update("organization", bson.M{"_id": f.org}, bson.M{"status": model.StatusDisable})
	f.call(t, "get_task_statistics", bson.M{"projectId": f.org.Hex()}, false)
	f.call(t, "get_task_statistics", bson.M{"projectId": f.empty.Hex()}, true)
	update("user_tokens", bson.M{"user_id": f.owner}, bson.M{"mcp_grant.platform": false})
	f.rpc(t, "tools/list", bson.M{}, 401)
	update("user_tokens", bson.M{"user_id": f.owner}, bson.M{"mcp_grant.tools": model.LegacyMCPTools()})
	require.NotContains(t, f.catalog(t), "get_inventory_quality")
	f.call(t, "get_inventory_quality", bson.M{"projectId": f.empty.Hex()}, false)
	for _, tool := range model.MCPPersonalTools() {
		f.call(t, tool, queries[tool].input, false)
	}
}

func (f *insightFixture) queries(t *testing.T) map[string]insightCase {
	t.Helper()
	p, task := f.org.Hex(), f.task.Hex()
	today := f.now.Format(time.DateOnly)
	cases := map[string]insightCase{
		"list_surface_services":        {bson.M{"projectId": p}, bson.M{"total": 2}},
		"list_surface_directories":     {bson.M{"projectId": p, "taskId": task}, bson.M{"total": 1}},
		"list_surface_js":              {bson.M{"projectId": p, "taskId": task}, bson.M{"total": 1}},
		"list_surface_sensitive_info":  {bson.M{"projectId": p, "taskId": task}, bson.M{"total": 1}},
		"list_surface_vulnerabilities": {bson.M{"projectId": p, "taskId": task}, bson.M{"total": 2}},

		"get_inventory_quality":     {bson.M{"projectId": p}, bson.M{"total": 2, "registered": 1, "unregistered": 1, "manual": 2, "withLabels": 1, "web": 1}},
		"get_asset_distribution":    {bson.M{"projectId": p, "groupBy": "domain"}, bson.M{"groupBy": "domain", "total": 2, "buckets": 1}},
		"list_inventory_records":    {bson.M{"projectId": p, "pageSize": 1}, bson.M{"total": 2}},
		"list_inventory_groups":     {bson.M{"projectId": p}, bson.M{"total": 1}},
		"get_inventory_group":       {bson.M{"projectId": p, "groupId": f.asset.Hex()}, bson.M{"total": 2}},
		"get_media_summary":         {bson.M{"projectId": p}, bson.M{"total": 2, "screenshots": 1, "classified": 1, "uniqueIcons": 1}},
		"list_asset_history":        {bson.M{"projectId": p, "assetId": f.asset.Hex()}, bson.M{"total": 2}},
		"compare_asset_versions":    {bson.M{"projectId": p, "assetId": f.asset.Hex(), "fromVersion": f.first.Hex(), "toVersion": f.second.Hex()}, bson.M{"labelsChanged": true, "categoryChanged": false}},
		"list_change_events":        {bson.M{"projectId": p, "taskId": task}, bson.M{"total": 2, "added": 1, "resolved": 1}},
		"get_task_statistics":       {bson.M{"projectId": p}, bson.M{"total": 1, "created": 1, "unknown": 0}},
		"get_task_progress":         {bson.M{"projectId": p, "taskId": task}, bson.M{"subtasks": 4, "completed": 1, "batches": 2, "progress": 25}},
		"get_task_log_totals":       {bson.M{"projectId": p, "taskId": task}, bson.M{"total": 2, "info": 1, "warnings": 1, "errors": 0}},
		"list_schedules":            {bson.M{"projectId": p}, bson.M{"total": 1}},
		"get_schedule":              {bson.M{"projectId": p, "scheduleId": f.schedule.Hex()}, bson.M{"status": "disable", "frequency": "once"}},
		"list_certificate_validity": {bson.M{"projectId": p, "taskId": task}, bson.M{"total": 4}},
		"get_certificate_validity":  {bson.M{"projectId": p, "taskId": task, "recordId": f.cert.Hex()}, bson.M{"status": "expired"}},
		"get_certificate_alerts":    {bson.M{"projectId": p, "taskId": task}, bson.M{"total": 2, "expired": 1, "expiringWithinSevenDays": 1}},
		"get_remediation_summary":   {bson.M{"projectId": p, "taskId": task}, bson.M{"total": 2, "open": 1, "fixed": 1, "ignored": 0}},
		"list_remediation_records":  {bson.M{"projectId": p, "taskId": task}, bson.M{"total": 2}},
		"get_remediation_record":    {bson.M{"projectId": p, "taskId": task, "recordId": f.remedy.Hex()}, bson.M{"status": "fixed", "fixedAt": iso(f.now)}},
		"get_record_coverage":       {bson.M{"projectId": p, "taskId": task}, bson.M{"remediation": 2, "directory": 1, "script": 1}},
		"list_review_records":       {bson.M{"projectId": p, "taskId": task, "kind": "directory"}, bson.M{"total": 1}},
		"get_review_record":         {bson.M{"projectId": p, "taskId": task, "kind": "script", "recordId": f.script.Hex()}, bson.M{"status": "unknown", "updatedAt": iso(f.now)}},
		"get_project_activity":      {bson.M{"projectId": p}, bson.M{}},
		"list_report_versions":      {bson.M{"projectId": p, "taskId": task}, bson.M{"total": 1}},
		"get_report_summary":        {bson.M{"projectId": p, "taskId": task, "versionId": f.report.Hex()}, bson.M{"versionId": f.report.Hex(), "assets": 2, "source": "current"}},
		"get_period_summary":        {bson.M{"projectId": p, "start": today, "end": today}, bson.M{"start": today, "end": today}},
		"get_platform_health":       {bson.M{}, bson.M{}},
		"get_policy_status":         {bson.M{}, bson.M{"registration": "enable", "servicePolicies": 1, "scriptPolicies": 1}},
		"get_notification_status":   {bson.M{}, bson.M{"filter": "enable"}},
		"get_integration_status":    {bson.M{}, bson.M{}},
		"get_template_totals":       {bson.M{}, bson.M{"profiles": 1, "templates": 1, "builtIn": 1, "categories": 1}},
		"get_dictionary_totals":     {bson.M{}, bson.M{}},
		"get_rule_totals":           {bson.M{}, bson.M{}},
		"get_classification_totals": {bson.M{}, bson.M{}},
		"list_catalog_revisions":    {bson.M{"kind": "preset"}, bson.M{"total": 1}},
		"get_catalog_revision":      {bson.M{"kind": "standard", "recordId": f.standard.Hex()}, bson.M{"enabled": true, "updatedAt": iso(f.now)}},
	}
	fingerprints := []any{
		map[string]any{"id": "fp-1", "name": "Example Product", "isBuiltin": true, "isActive": false, "matchedConditions": "title == Example"},
		map[string]any{"id": "fp-2", "name": "Example Active", "isBuiltin": false, "isActive": true, "matchedConditions": "/example responded 200"},
	}
	rule := map[string]any{"pocId": "", "pocName": "example-rule", "templateId": "", "severity": "high", "matched": true,
		"matchedUrl": "", "details": "title matched", "output": "", "pocType": "", "tags": nil}
	cases[model.MCPBatchProgress] = insightCase{bson.M{"taskId": f.progress}, bson.M{
		"code": 0, "msg": "", "taskId": f.progress, "status": "running", "total": 8, "completed": 3, "matched": 1, "url": batchTarget}}
	cases[model.MCPBatchResult] = insightCase{bson.M{"taskId": f.receipt}, bson.M{
		"code": 0, "msg": "", "taskId": f.receipt, "status": "completed", "total": 12, "matched": 2, "url": batchTarget, "results": fingerprints}}
	cases[model.MCPValidationResult] = insightCase{bson.M{"batchId": f.batchV}, bson.M{
		"code": 0, "msg": "查询成功", "status": "PARTIAL", "completedCount": 1, "totalCount": 2,
		"results": []any{rule}, "createTime": "", "updateTime": ""}}
	cases[model.MCPSearch] = insightCase{bson.M{"platform": "fofa", "query": "domain=\"example.test\""}, bson.M{
		"code": 0, "msg": "success", "total": 2, "list": []any{
			onlineRow("search-result.example.test", "198.51.100.9", 443, "https", "Example"),
			onlineRow("second.example.test", "198.51.100.10", 80, "http", ""),
		}}}
	previewArgs := bson.M{"target": "192.0.2.0/29\n198.51.100.1"}
	cases[model.MCPChunkPreview] = insightCase{previewArgs, bson.M(nativePreview(t, previewArgs))}
	return cases
}

// Every column of the native OnlineSearchResult, in the console's JSON shape.
// JSON numbers decode as float64, so the expected rows use the same type.
func onlineRow(host, ip string, port float64, protocol, title string) map[string]any {
	return map[string]any{"host": host, "ip": ip, "port": port, "protocol": protocol, "domain": "", "title": title,
		"server": "", "country": "", "city": "", "banner": "", "icp": "", "product": "", "os": ""}
}

// Chunk preview is local computation; the expected MCP body is the native
// console response, including the derived estimates.
func nativePreview(t *testing.T, args bson.M) map[string]any {
	t.Helper()
	number := func(key string) int {
		n, _ := args[key].(int)
		return n
	}
	config, _ := json.Marshal(args["config"])
	native, err := logic.NewChunkPreviewLogic(t.Context(), &svc.ServiceContext{}).ChunkPreview(&types.ChunkPreviewReq{
		Target: args["target"].(string), Config: string(config),
		MaxTargetsPerChunk: number("maxTargetsPerChunk"), MinChunkSize: number("minChunkSize"), MaxChunkSize: number("maxChunkSize"),
	})
	require.NoError(t, err)
	raw, err := json.Marshal(native)
	require.NoError(t, err)
	var want bson.M
	require.NoError(t, json.Unmarshal(raw, &want))
	return map[string]any(want)
}

// Chunk preview is local computation, so the bridge result must equal the
// native console logic byte for byte, including the derived estimates.
func TestMCPChunkPreviewNativeMongo(t *testing.T) {
	f := newInsightFixture(t)
	for _, args := range []bson.M{
		{"target": "192.0.2.0/29\n198.51.100.1"},
		{"target": "example.test,10.0.0.0/24", "maxTargetsPerChunk": 20, "minChunkSize": 5, "maxChunkSize": 200,
			"config": bson.M{"portscan": bson.M{"enable": true}, "pocscan": bson.M{"enable": true}}},
	} {
		out := f.call(t, model.MCPChunkPreview, args, true)
		require.Equal(t, nativePreview(t, args), out)
		require.EqualValues(t, 0, out["code"])
	}
	split := f.call(t, model.MCPChunkPreview, bson.M{"target": "10.0.0.0/24"}, true)
	require.Equal(t, true, split["needSplit"])
	require.Greater(t, split["chunkCount"], float64(1))
	for _, args := range []bson.M{
		{}, {"target": ""}, {"target": 1}, {"target": "1.1.1.1", "projectId": f.org.Hex()},
		{"target": "1.1.1.1", "maxTargetsPerChunk": 0}, {"target": "1.1.1.1", "maxChunkSize": -1},
		{"target": "1.1.1.1", "config": "raw"},
	} {
		f.call(t, model.MCPChunkPreview, args, false)
	}
	// Native validation failures are business responses for the holder, not transport errors.
	for _, args := range []bson.M{
		{"target": "1.1.1.1", "minChunkSize": 90, "maxChunkSize": 50},
		{"target": "1.1.1.1", "maxTargetsPerChunk": 150, "maxChunkSize": 100},
	} {
		invalid := f.call(t, model.MCPChunkPreview, args, true)
		require.EqualValues(t, 400, invalid["code"])
		require.Contains(t, invalid["msg"], "分片配置无效")
	}
}

func TestMCPInsightCallsMongo(t *testing.T) {
	f := newInsightFixture(t)
	queries := f.queries(t)
	require.ElementsMatch(t, slices.Collect(maps.Keys(middleware.MCPReadPolicies())), slices.Collect(maps.Keys(queries)))
	for name, q := range queries {
		t.Run(name, func(t *testing.T) {
			out := f.call(t, name, q.input, true)
			if _, complete := q.expected["code"]; complete && model.IsPersonalTool(name) {
				require.Len(t, out, len(q.expected))
			}
			for key, expected := range q.expected {
				require.EqualValues(t, expected, out[key], key)
			}
			switch name {
			case "get_period_summary", "get_project_activity":
				require.EqualValues(t, 1, out["inventory"].(map[string]any)["created"])
				require.EqualValues(t, 2, out["inventory"].(map[string]any)["updated"])
				require.EqualValues(t, 1, out["tasks"].(map[string]any)["total"])
			case "get_platform_health":
				require.NotEmpty(t, out["sampledAt"])
			case "get_policy_status":
				require.Equal(t, map[string]any{"total": float64(2), "registered": float64(1), "missing": float64(1)}, out["inventory"])
			case "get_notification_status":
				require.Positive(t, out["supported"])
				require.EqualValues(t, 1, out["channels"].(map[string]any)["enabled"])
			case "get_integration_status":
				require.EqualValues(t, 1, out["ai"].(map[string]any)["enabled"])
				require.EqualValues(t, 0, out["other"].(map[string]any)["total"])
				require.Positive(t, out["supportedProviders"])
			case "get_rule_totals", "get_dictionary_totals", "get_classification_totals":
				items := out["list"].([]any)
				require.Len(t, items, 3)
				for _, item := range items {
					require.EqualValues(t, 1, item.(map[string]any)["enabled"])
				}
			case "list_inventory_records":
				require.Len(t, out["list"], 1)
			}
			// Project fields are forbidden for global tools and checked against
			// the credential for tenant tools, even when an ID is otherwise valid.
			bad := maps.Clone(q.input)
			bad["projectId"] = f.other.Hex()
			f.call(t, name, bad, false)
			if _, ok := q.input["taskId"]; ok {
				bad = maps.Clone(q.input)
				bad["taskId"] = f.otherTask.Hex()
				f.call(t, name, bad, false)
			}
			bad = maps.Clone(q.input)
			bad["query"] = bson.M{"$ne": nil}
			f.call(t, name, bad, false)
		})
	}
}
