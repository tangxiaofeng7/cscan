package logic

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"
	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestInventoryGlobalConfirmation(t *testing.T) {
	const preview = `{"scope":"global","preview":true}`
	for _, media := range []string{"text/plain", "application/json; bad", "application/json; charset=utf-8"} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(preview))
		r.Header.Set("Content-Type", media)
		_, ok := parseGlobalClear(r)
		require.Equal(t, media == "application/json; charset=utf-8", ok)
	}
	oversized := `{"scope":"global","preview":true}` + strings.Repeat(" ", 4096) + "{}"
	_, accepted := parseGlobalClear(httptest.NewRequest("POST", "/", strings.NewReader(oversized)))
	require.False(t, accepted)
	for _, body := range []string{"", "{}", `{"scope":"global","confirm":true,"expectedCount":4}`, `{"targetId":"a","scope":"global","confirm":true,"expectedCount":4}`, `{"scope":"global","confirm":true}`, `{"scope":"global","preview":true,"confirm":true,"expectedCount":4}`, `{"scope":"global","confirm":true,"expectedCount":0}`} {
		_, ok := parseGlobalClear(httptest.NewRequest("POST", "/", strings.NewReader(body)))
		require.False(t, ok, body)
	}
	for _, body := range []string{`{"scope":"global","preview":true}`, `{"scope":"global","confirm":true,"expectedCount":4,"previewId":"` + strings.Repeat("a", 64) + `"}`} {
		_, ok := parseGlobalClear(httptest.NewRequest("POST", "/", strings.NewReader(body)))
		require.True(t, ok)
		_, ok = parseGlobalClear(httptest.NewRequest("POST", "/?filter=abc", strings.NewReader(body)))
		require.False(t, ok)
	}
}

func TestReviewedGlobalClearMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	// The current global collection can contain both legacy workspace
	// labels and records with no label. The preview must include all three.
	rows := db.Collection("vul")
	_, err := rows.InsertMany(ctx, []any{
		bson.M{"workspace_id": "alpha"}, bson.M{"workspace_id": "beta"}, bson.M{"legacy": true},
	})
	require.NoError(t, err)
	_, err = db.Collection("asset").InsertOne(ctx, bson.M{"keep": true})
	require.NoError(t, err)
	handler := GlobalClearHandler(&svc.ServiceContext{MongoDB: db}, "vul")
	type receipt struct {
		Code         *int
		Count        int
		DeletedCount int
		PreviewID    string
	}
	call := func(body string, code int) receipt {
		t.Helper()
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequestWithContext(ctx, "POST", "/", strings.NewReader(body)))
		var result receipt
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.NotNil(t, result.Code)
		require.Equal(t, code, *result.Code)
		return result
	}
	count := func(collection string, want int64) {
		t.Helper()
		n, err := db.Collection(collection).CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.Equal(t, want, n)
	}
	const preview = `{"scope":"global","preview":true}`
	first := call(preview, 0)
	require.Equal(t, 3, first.Count)
	require.Zero(t, first.DeletedCount)
	require.NotEmpty(t, first.PreviewID)
	for _, input := range []string{
		`"confirm":false,"confirm":true,"expectedCount":3`,
		`"confirm":true,"ExpectedCount":3`,
		`"confirm":true,"expectedCount":4,"expected\u0043ount":3`,
		`"confirm":true,"expectedCount":3,"preview":null`,
		`"confirm":true,"expectedCount":3.0`,
		`"confirm":true,"expectedCount":3,"filter":{}`,
	} {
		rejected := call(`{"scope":"global","previewId":"`+first.PreviewID+`",`+input+`}`, 400)
		require.Zero(t, rejected.DeletedCount)
	}
	require.Equal(t, first, call(preview, 0))
	count("vul", 3)
	_, err = rows.InsertOne(ctx, bson.M{"workspace_id": "new"})
	require.NoError(t, err)
	stale := call(`{"scope":"global","confirm":true,"expectedCount":3,"previewId":"`+first.PreviewID+`"}`, 409)
	require.Zero(t, stale.DeletedCount)
	count("vul", 4)
	current := call(preview, 0)
	require.Equal(t, 4, current.Count)
	require.NotEqual(t, first.PreviewID, current.PreviewID)
	result := call(`{"scope":"global","confirm":true,"expectedCount":4,"previewId":"`+current.PreviewID+`"}`, 0)
	require.Equal(t, 4, result.DeletedCount)
	count("vul", 0)
	count("asset", 1)
}

func TestInventoryOrganizationPaging(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("organization 101 with literal search", func(mt *mtest.T) {
		store := &svc.ServiceContext{OrganizationModel: model.NewOrganizationModel(mt.DB)}
		mt.AddMockResponses(
			mtest.CreateCursorResponse(0, "test.organization", mtest.FirstBatch, bson.D{{Key: "n", Value: 101}}),
			mtest.CreateCursorResponse(0, "test.organization", mtest.FirstBatch, bson.D{{Key: "name", Value: "A.B 101"}}),
		)
		result, err := NewOrganizationListLogic(context.Background(), store).OrganizationList(&types.PageReq{Page: 2, PageSize: 100, Keyword: " A.B "})
		require.NoError(mt, err)
		require.Zero(mt, result.Code)
		require.Equal(mt, 101, result.Total)
		require.Len(mt, result.List, 1)
		require.Equal(mt, "A.B 101", result.List[0].Name)
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 2)
		cmd := events[1].Command
		require.Equal(mt, int64(100), cmd.Lookup("skip").AsInt64())
		require.Equal(mt, int64(100), cmd.Lookup("limit").AsInt64())
		pattern, flags := cmd.Lookup("filter", "$or", "0", "name").Regex()
		require.Equal(mt, `A\.B`, pattern)
		require.Equal(mt, "i", flags)
		require.Equal(mt, int64(-1), cmd.Lookup("sort", "_id").AsInt64())
	})
}

func TestInventoryExpectedCountsParsing(t *testing.T) {
	body := `{"targetId":"domain:example.test","deleteAssets":true,"confirm":true,"expected":{"asset":3,"vul":0,"dirscan_result":2,"jsfinder":1,"shared":0}}`
	r := httptest.NewRequest("POST", "/", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	var req types.AssetTargetDeleteReq
	require.NoError(t, httpx.Parse(r, &req))
	require.Equal(t, map[string]int64{"asset": 3, "vul": 0, "dirscan_result": 2, "jsfinder": 1, "shared": 0}, req.Expected)
}

func TestInventorySnapshots(t *testing.T) {
	now := time.Now()
	first := now.Add(-time.Hour)
	m := model.AssetTargetMeta{TotalAssetServices: 7, RiskVulnTotal: 4, SnapshotAt: map[string]time.Time{"services": first, "risk": first}}
	var risk types.AssetTargetRiskStats
	fields := applyInventorySnapshot(&m, &types.AssetTargetExposureStats{Ips: 2}, &risk, 0, map[string]bool{"risk": true, "services": true}, now)
	require.Equal(t, 7, m.TotalAssetServices)
	require.Equal(t, 4, risk.VulnTotal)
	require.Equal(t, 2, m.ExposureIps)
	require.NotContains(t, fields, "risk_vuln_total")
	require.NotContains(t, fields, "total_asset_services")
	require.Equal(t, "stale", inventorySnapshots(&m)["risk"].State)
	require.Equal(t, "fresh", inventorySnapshots(&m)["exposure"].State)
	require.Equal(t, "unavailable", inventorySnapshots(&model.AssetTargetMeta{})["risk"].State)
	applyInventorySnapshot(&m, &types.AssetTargetExposureStats{}, &types.AssetTargetRiskStats{}, 0, nil, now)
	require.Zero(t, m.TotalAssetServices)
	require.Equal(t, "fresh", inventorySnapshots(&m)["risk"].State)
}

func TestInventoryRegistration(t *testing.T) {
	var r types.InventoryRegistration
	require.NoError(t, validateRegistration(&r))
	r.AssetAffiliation = "  " + strings.Repeat("部", 200) + " "
	require.NoError(t, validateRegistration(&r))
	require.Equal(t, strings.Repeat("部", 200), r.AssetAffiliation)
	r.AssetAffiliation += "门"
	require.Error(t, validateRegistration(&r))
	r = types.InventoryRegistration{ResponsiblePerson: " 张三 "}
	require.NoError(t, validateRegistration(&r))
	require.Equal(t, "张三", r.ResponsiblePerson)
	r.ResponsiblePerson = strings.Repeat("姓", 201)
	require.Error(t, validateRegistration(&r))
	old := metaToItem(model.AssetTargetMeta{ScanStatus: "completed"})
	require.Empty(t, old.RelatedTaskStatus)
	require.Equal(t, "unknown", old.ScanStatus)
	summary := attackSurfaceTargetFromMeta(model.AssetTargetMeta{ScanStatus: "completed", RelatedTaskStatus: "partial"})
	require.Equal(t, "unknown", summary.ScanStatus)
	require.Equal(t, "partial", summary.RelatedTaskStatus)
}

func TestInventoryPageReadsCurrentMetadata(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, archived := range []bool{false, true} {
		name := "current"
		if archived {
			name = "archived"
		}
		mt.Run(name, func(mt *mtest.T) {
			now := time.Now()
			last := lastAssetTargetSync.Swap(now.UnixMilli())
			defer lastAssetTargetSync.Store(last)
			s := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
			defer s.QueryCache.Stop()
			mt.AddMockResponses(mtest.CreateSuccessResponse())
			s.GetAssetTargetMetaModel()
			mt.ClearMockResponses()
			l := NewAssetTargetListLogic(mt.Context(), s)
			// Another process can change labels, archive a row, or restore into
			// a previously empty page without touching this process's cache.
			for _, label := range []string{"before", "after", "", "restored"} {
				mt.ClearEvents()
				if label == "" {
					mt.AddMockResponses(reportCursor("asset_target_meta"))
				} else {
					meta := bson.D{
						{Key: "_id", Value: "ip:192.0.2.44"}, {Key: "archived", Value: archived},
						{Key: "target_type", Value: "ip"}, {Key: "target_value", Value: "192.0.2.44"},
						{Key: "labels", Value: bson.A{label}}, {Key: "risk_updated_at", Value: now},
						{Key: "snapshot_at", Value: bson.M{"services": now, "exposure": now, "risk": now}},
					}
					mt.AddMockResponses(reportCursor("asset_target_meta", bson.D{{Key: "n", Value: 1}}),
						reportCursor("asset_target_meta", meta), reportCursor("maintask"))
				}
				res, err := l.AssetTargetList(&types.AssetTargetListReq{Page: 1, PageSize: 10, Archived: archived})
				require.NoError(mt, err)
				require.Zero(mt, res.Code)
				if label == "" {
					require.Zero(mt, res.Total)
					require.Empty(mt, res.List)
				} else {
					require.Len(mt, res.List, 1)
					require.Equal(mt, []string{label}, res.List[0].Labels)
					require.Equal(mt, archived, res.List[0].Archived)
				}
				events := mt.GetAllStartedEvents()
				require.NotEmpty(mt, events)
				match := events[0].Command.Lookup("pipeline", "0", "$match", "archived")
				if archived {
					require.True(mt, match.Boolean())
				} else {
					require.True(mt, match.Document().Lookup("$ne").Boolean())
				}
			}
			mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "unavailable"}))
			res, err := l.AssetTargetList(&types.AssetTargetListReq{Page: 1, PageSize: 10, Archived: archived})
			require.Error(mt, err)
			require.Nil(mt, res)
		})
	}
}

func TestInventoryUnconfirmedTargetReplayInvalidatesSummary(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("target saved before receipt acknowledgement failed", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
		defer s.QueryCache.Stop()
		ok := mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1})
		mt.AddMockResponses(ok, ok)
		s.GetAssetModel()
		s.GetAssetTargetMetaModel()
		mt.ClearMockResponses()
		mt.ClearEvents()
		id := primitive.NewObjectID()
		const host = "192.0.2.44"
		event := &model.AssetHistory{
			Id: primitive.NewObjectID(), AssetId: id.Hex(), Host: host, CreateTime: time.Now(),
			ManualTarget: &model.ManualTargetUpdate{Host: host, Labels: []string{"pending"}},
		}
		mt.AddMockResponses(reportCursor("asset", bson.D{{Key: "_id", Value: id}, {Key: "pending_manual", Value: event}}),
			ok, ok, mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "unconfirmed"}))
		s.QueryCache.Set("asset_stat:parent", 7)
		reply, err := NewAssetAddLabelLogic(mt.Context(), s).AssetAddLabel(&types.AssetAddLabelReq{Id: id.Hex(), Label: "later"})
		require.NoError(mt, err)
		require.Equal(mt, 500, reply.Code)
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 4)
		require.Equal(mt, "asset_target_meta", events[2].Command.Lookup("update").StringValue())
		require.Equal(mt, "pending", events[2].Command.Lookup("updates", "0", "u", "$addToSet", "labels", "$each", "0").StringValue())
		require.Equal(mt, "", events[3].Command.Lookup("updates", "0", "u", "$unset", "pending_manual").StringValue())
		require.False(mt, s.QueryCache.Exists("asset_stat:parent"))
	})
}

func TestInventoryArchive(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("archive and restore keep current and historical data", func(mt *mtest.T) {
		store := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
		defer store.QueryCache.Stop()
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		store.GetAssetTargetMetaModel()
		mt.ClearMockResponses()
		mt.ClearEvents()
		logic := NewAssetTargetDeleteLogic(context.Background(), store)
		id := "domain:example.test"
		row := func(archived bool) bson.D {
			return mtest.CreateCursorResponse(0, "test.asset_target_meta", mtest.FirstBatch, bson.D{{Key: "_id", Value: id}, {Key: "archived", Value: archived}})
		}
		for _, restore := range []bool{false, true} {
			mt.AddMockResponses(row(restore), mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}, bson.E{Key: "nModified", Value: 1}))
			result, err := logic.AssetTargetDelete(&types.AssetTargetDeleteReq{TargetId: id, Confirm: true, Restore: restore})
			require.NoError(mt, err)
			require.Zero(mt, result.Code)
			require.Equal(mt, "success", result.Results["target"].State)
			store.QueryCache.Set("asset_stat", 1)
			mt.AddMockResponses(row(!restore), mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 8, Message: "unconfirmed"}))
			result, err = logic.AssetTargetDelete(&types.AssetTargetDeleteReq{TargetId: id, Confirm: true, Restore: !restore})
			require.NoError(mt, err)
			require.Equal(mt, 409, result.Code)
			require.Equal(mt, "unconfirmed", result.Results["target"].State)
			require.False(mt, store.QueryCache.Exists("asset_stat"))
		}
		for _, evt := range mt.GetAllStartedEvents() {
			require.NotEqual(mt, "delete", evt.CommandName)
		}
	})
	mt.Run("changed preview cannot remove rows", func(mt *mtest.T) {
		store := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
		defer store.QueryCache.Stop()
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		store.GetAssetTargetMetaModel()
		mt.ClearMockResponses()
		mt.ClearEvents()
		id := "domain:example.test"
		load := func(assetID primitive.ObjectID) {
			mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.asset_target_meta", mtest.FirstBatch, bson.D{{Key: "_id", Value: id}}))
			mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.asset", mtest.FirstBatch, bson.D{
				{Key: "_id", Value: assetID}, {Key: "historyReady", Value: true},
			}))
			for range 7 {
				mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.asset", mtest.FirstBatch))
			}
		}
		original := primitive.NewObjectID()
		load(original)
		logic := NewAssetTargetDeleteLogic(context.Background(), store)
		preview, err := logic.AssetTargetDelete(&types.AssetTargetDeleteReq{TargetId: id, DeleteAssets: true, Preview: true})
		require.NoError(mt, err)
		require.Zero(mt, preview.Code)
		require.Len(mt, preview.PreviewID, 64)
		req := &types.AssetTargetDeleteReq{TargetId: id, Confirm: true, DeleteAssets: true, PreviewID: preview.PreviewID, Expected: map[string]int64{"asset": 1, "vul": 0, "jsfinder": 0, "dirscan_result": 0, "shared": 0}}
		load(primitive.NewObjectID())
		result, err := logic.AssetTargetDelete(req)
		require.NoError(mt, err)
		require.Equal(mt, 409, result.Code)
		require.Empty(mt, result.Results)
		load(original)
		req.Expected["asset"] = 2
		result, err = logic.AssetTargetDelete(req)
		require.NoError(mt, err)
		require.Equal(mt, 409, result.Code)
		for _, evt := range mt.GetAllStartedEvents() {
			require.NotEqual(mt, "delete", evt.CommandName)
		}
		req.Expected["asset"] = 1
		load(original)
		mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0}))
		result, err = logic.AssetTargetDelete(req)
		require.NoError(mt, err)
		require.Equal(mt, 409, result.Code)
		require.Equal(mt, "failed", result.Results["asset"].State)
		require.NotContains(mt, result.Results, "target")
	})
	mt.Run("global preview rejects row replacement", func(mt *mtest.T) {
		handler := GlobalClearHandler(&svc.ServiceContext{MongoDB: mt.DB}, "vul")
		call := func(id primitive.ObjectID, body string) map[string]any {
			mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.vul", mtest.FirstBatch, bson.D{{Key: "_id", Value: id}}))
			w := httptest.NewRecorder()
			handler(w, httptest.NewRequest("POST", "/", strings.NewReader(body)))
			var response map[string]any
			require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &response))
			return response
		}
		preview := call(primitive.NewObjectID(), `{"scope":"global","preview":true}`)
		require.Equal(mt, float64(1), preview["count"])
		id := preview["previewId"].(string)
		result := call(primitive.NewObjectID(), `{"scope":"global","confirm":true,"expectedCount":1,"previewId":"`+id+`"}`)
		require.Equal(mt, float64(409), result["code"])
		for _, evt := range mt.GetAllStartedEvents() {
			require.Equal(mt, "find", evt.CommandName)
		}
	})
}
