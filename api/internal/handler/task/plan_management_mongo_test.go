package task

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"cscan/api/internal/handler/asset"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
)

// Only metadata for disabled records. No Redis, scheduler, workers or HTTP listener.
func TestPlanManagementMongo(t *testing.T) {
	// 在一次查询的确定边界由独立连接写入合成变更。无需等待计时器或调度服务。
	var beforeFind func(string)
	ctx, db, peer := openMonitoredPlanRecordsMongo(t, &event.CommandMonitor{
		Started: func(_ context.Context, e *event.CommandStartedEvent) {
			if e.CommandName == "find" && beforeFind != nil {
				beforeFind(e.Command.Lookup("find").StringValue())
			}
		},
	})
	uid := primitive.NewObjectID()
	ctx = context.WithValue(ctx, middleware.UserIdKey, uid.Hex())
	_, err := db.Collection(model.UserCollection).InsertOne(ctx, bson.M{
		"_id": uid, "role": "editor", "status": model.StatusEnable,
	})
	require.NoError(t, err)
	_, err = db.Collection(model.RoleCollection).InsertOne(ctx, bson.M{
		"name": "editor", "menu_paths": bson.A{"/cron-task/edit/:id", "/space-engine/cron-task"},
	})
	require.NoError(t, err)
	editor := func(db *mongo.Database) *svc.ServiceContext {
		return &svc.ServiceContext{
			MongoDB: db, UserModel: model.NewUserModel(db), RoleModel: model.NewRoleModel(db),
			CronTaskModel: model.NewCronTaskModel(db),
		}
	}
	s := editor(db)
	plans := db.Collection("cron_task")
	read := func(t *testing.T, id string) bson.Raw {
		t.Helper()
		doc, err := plans.FindOne(ctx, bson.M{"cron_task_id": id}).Raw()
		require.NoError(t, err)
		return doc
	}
	post := func(handler http.HandlerFunc, url string, body []byte) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler(w, r)
		return w
	}
	t.Run("organization review is read-only and a changed owner prevents saving", func(t *testing.T) {
		orgs := db.Collection("organization")
		a, b := primitive.NewObjectID(), primitive.NewObjectID()
		_, err := orgs.InsertMany(ctx, []any{
			bson.M{"_id": a, "status": model.StatusEnable, "name": "甲"},
			bson.M{"_id": b, "status": model.StatusEnable, "name": "乙"},
		})
		require.NoError(t, err)
		rows := db.Collection("asset")
		_, err = rows.InsertMany(ctx, []any{
			bson.M{"host": "192.0.2.1", "org_id": a.Hex()},
			bson.M{"host": "192.0.2.2", "org_id": b.Hex()},
			bson.M{"host": "192.0.2.3", "org_id": a.Hex()},
			bson.M{"host": "192.0.2.4", "org_id": a.Hex()},
			bson.M{"host": "192.0.2.4"},
			bson.M{"host": "192.0.2.5"},
			bson.M{"host": "192.0.2.6", "org_id": a.Hex()},
			bson.M{"host": "192.0.2.7", "org_id": a.Hex()},
			bson.M{"host": "fixture.invalid", "org_id": b.Hex(), "ip": bson.M{"ipv4": bson.A{bson.M{"ip": "192.0.2.3"}}}},
		})
		require.NoError(t, err)
		meta := db.Collection("asset_target_meta")
		for _, value := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5", "192.0.2.6"} {
			_, err = meta.InsertOne(ctx, bson.M{"_id": "ip:" + value, "target_type": "ip", "target_value": value, "archived": value == "192.0.2.6"})
			require.NoError(t, err)
		}
		readMeta := func() []bson.Raw {
			cur, err := meta.Find(ctx, bson.M{})
			require.NoError(t, err)
			var docs []bson.Raw
			require.NoError(t, cur.All(ctx, &docs))
			return docs
		}
		before := readMeta()
		list := func(org string) types.AssetTargetListResp {
			body, err := json.Marshal(map[string]any{"orgId": org, "reviewIds": []string{"ip:192.0.2.1"}})
			require.NoError(t, err)
			w := post(asset.AssetTargetListHandler(s), "/api/v1/asset/target/list", body)
			var result types.AssetTargetListResp
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			return result
		}
		first, second := list(a.Hex()), list(b.Hex())
		require.Zero(t, first.Code, first.Msg)
		require.Equal(t, a.Hex(), first.VerifiedOrgId)
		require.True(t, first.SelectionVerified)
		require.EqualValues(t, 1, first.Total)
		require.Len(t, first.List, 1)
		require.Equal(t, "ip:192.0.2.1", first.List[0].Id)
		require.Zero(t, second.Code, second.Msg)
		require.Equal(t, b.Hex(), second.VerifiedOrgId)
		require.False(t, second.SelectionVerified)
		require.Len(t, second.List, 1)
		require.Equal(t, "ip:192.0.2.2", second.List[0].Id)
		for _, tc := range []struct {
			total        int
			organization string
			query        string
			verified     bool
		}{
			{1, a.Hex(), "2.1", true}, {1, a.Hex(), "2.2", false},
			{2, a.Hex(), "", false}, {1, b.Hex(), "", false}, {1, "", "", false},
		} {
			body, err := json.Marshal(map[string]any{"reviewTotal": tc.total, "orgId": tc.organization, "query": tc.query, "reviewIds": []string{"ip:192.0.2.1"}})
			require.NoError(t, err)
			w := post(asset.AssetTargetListHandler(s), "/api/v1/asset/target/list", body)
			var result types.AssetTargetListResp
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			if tc.verified {
				require.Zero(t, result.Code, result.Msg)
				require.Equal(t, []string{"ip:192.0.2.1"}, result.ReviewedIDs)
			} else {
				require.NotZero(t, result.Code)
				require.Empty(t, result.ReviewedIDs)
			}
		}
		require.Equal(t, before, readMeta(), "review must neither sync new IDs nor modify snapshots")
		_, err = plans.InsertOne(ctx, bson.M{"cron_task_id": "review", "name": "原记录", "task_type": "scan", "status": "disable"})
		require.NoError(t, err)
		initial := read(t, "review")
		snapshot, err := s.CronTaskModel.FindRecordForEdit(ctx, "review")
		require.NoError(t, err)
		require.NotEmpty(t, snapshot.EditRevision())
		ids := []string{first.List[0].Id}
		_, err = ResolveAssetTargets(ctx, s, ids, a.Hex())
		require.NoError(t, err)
		body, err := json.Marshal(map[string]any{
			"id": "review", "editRevision": snapshot.EditRevision(), "name": "待复核", "taskType": "scan",
			"scheduleType": "once", "scheduleTime": "2099-01-01 00:00:00",
			"targetMode": "asset", "assetIds": ids, "orgId": a.Hex(), "config": "{}",
		})
		require.NoError(t, err)
		templateID := primitive.NewObjectID()
		s.ScanTemplateModel = model.NewScanTemplateModel(db)
		_, err = db.Collection("scan_template").InsertOne(ctx, bson.M{"_id": templateID, "config": "{}"})
		require.NoError(t, err)
		withTemplate, err := json.Marshal(map[string]any{
			"id": "review", "editRevision": snapshot.EditRevision(), "name": "待复核", "taskType": "scan",
			"scheduleType": "once", "scheduleTime": "2099-01-01 00:00:00",
			"targetMode": "asset", "assetIds": ids, "orgId": a.Hex(), "configSource": "template", "templateId": templateID.Hex(),
		})
		require.NoError(t, err)
		for _, tc := range []struct {
			name, during, collection string
			filter, change, restore  bson.M
			payload                  []byte
		}{
			{"organization disabled during review", "asset", "organization", bson.M{"_id": a}, bson.M{"status": model.StatusDisable}, bson.M{"status": model.StatusEnable}, body},
			{"record archived during review", "asset", "asset_target_meta", bson.M{"_id": ids[0]}, bson.M{"archived": true}, bson.M{"archived": false}, body},
			{"ownership changed during template lookup", "scan_template", "asset", bson.M{"host": "192.0.2.1"}, bson.M{"org_id": b.Hex()}, bson.M{"org_id": a.Hex()}, withTemplate},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var changed *mongo.UpdateResult
				var mutationErr error
				beforeFind = func(collection string) {
					if collection != tc.during {
						return
					}
					beforeFind = nil
					changed, mutationErr = peer.Collection(tc.collection).UpdateOne(ctx, tc.filter, bson.M{"$set": tc.change})
				}
				defer func() {
					beforeFind = nil
					_, err := peer.Collection(tc.collection).UpdateOne(ctx, tc.filter, bson.M{"$set": tc.restore})
					require.NoError(t, err)
				}()
				// 仅验证保存前置条件。即便测试回归，缺少实际写入所需的权限上下文也会阻止写入。
				req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/task/cron/update", nil)
				var input CronTaskSaveReq
				require.NoError(t, json.Unmarshal(tc.payload, &input))
				w := httptest.NewRecorder()
				savePlan(w, req, s, input, snapshot, true, nil)
				require.NoError(t, mutationErr)
				require.NotNil(t, changed)
				require.EqualValues(t, 1, changed.ModifiedCount)
				var result types.BaseResp
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
				require.Equal(t, 400, result.Code, result.Msg)
				require.Contains(t, result.Msg, "归属")
				require.Equal(t, initial, read(t, "review"))
			})
		}
		_, err = rows.UpdateOne(ctx, bson.M{"host": "192.0.2.1"}, bson.M{"$set": bson.M{"org_id": b.Hex()}})
		require.NoError(t, err)
		w := post(CronTaskUpdateHandler(s), "/api/v1/task/cron/update", body)
		var result types.BaseResp
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, 400, result.Code, result.Msg)
		require.Contains(t, result.Msg, "归属")
		require.Equal(t, initial, read(t, "review"))
		require.False(t, list(a.Hex()).SelectionVerified)
		_, err = orgs.UpdateByID(ctx, b, bson.M{"$set": bson.M{"status": model.StatusDisable}})
		require.NoError(t, err)
		denied := list(b.Hex())
		require.NotZero(t, denied.Code)
		require.Empty(t, denied.List)
		require.Empty(t, denied.VerifiedOrgId)
		require.Equal(t, before, readMeta())
	})
	t.Run("two concurrent space edits preserve hidden fields and status", func(t *testing.T) {
		_, err := plans.InsertOne(ctx, bson.M{
			"cron_task_id": "space", "name": "原名", "task_type": "space_engine", "status": "disable",
			"max_results": 17, "legacy": bson.A{nil, "opaque", int64(7)}, "schedule_type": "once",
			"schedule_time": "2020-01-01 09:00:00", "next_run_time": "历史显示值",
		})
		require.NoError(t, err)
		before := read(t, "space")
		type receipt struct {
			name string
			w    *httptest.ResponseRecorder
		}
		start := make(chan struct{})
		results := make(chan receipt, 2)
		for name, writer := range map[string]*svc.ServiceContext{"甲": s, "乙": editor(peer)} {
			snap, err := writer.CronTaskModel.FindRecordForEdit(ctx, "space")
			require.NoError(t, err)
			body, err := json.Marshal(map[string]string{"id": "space", "name": name, "editRevision": snap.EditRevision()})
			require.NoError(t, err)
			go func() {
				<-start
				results <- receipt{name, post(SpacePlanUpdateHandler(writer), "/api/v1/task/cron/space/update", body)}
			}()
		}
		close(start)
		var codes []int
		winner := ""
		for range 2 {
			r := <-results
			var result types.BaseResp
			require.NoError(t, json.Unmarshal(r.w.Body.Bytes(), &result))
			codes = append(codes, result.Code)
			if result.Code == 0 {
				winner = r.name
			}
		}
		require.ElementsMatch(t, []int{0, 409}, codes)
		after := read(t, "space")
		require.Equal(t, winner, after.Lookup("name").StringValue())
		for _, key := range []string{"_id", "max_results", "status", "legacy", "schedule_type", "schedule_time", "next_run_time"} {
			require.Equal(t, before.Lookup(key), after.Lookup(key), key)
		}
	})
	t.Run("partial delete reports actual counts and never removes the unselected record", func(t *testing.T) {
		for _, id := range []string{"a", "b", "keep"} {
			_, err := plans.InsertOne(ctx, bson.M{"cron_task_id": id, "name": id, "task_type": "scan", "status": "disable"})
			require.NoError(t, err)
		}
		before := read(t, "keep")
		const path = "/api/v1/task/cron/batchDelete"
		admin := context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
		req := httptest.NewRequestWithContext(admin, http.MethodPost, path, bytes.NewBufferString(`{"ids":["a","b","missing"]}`))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		middleware.ConsoleAccess(http.MethodPost, path, s.ConsoleRole, false, CronTaskBatchDeleteHandler(s))(w, req)
		require.Equal(t, http.StatusOK, w.Code)
		var result struct {
			Code int               `json:"code"`
			Data planDeleteReceipt `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, 409, result.Code)
		require.Equal(t, planDeleteReceipt{Requested: 3, Deleted: 2, Missing: 1}, result.Data)
		n, err := plans.CountDocuments(ctx, bson.M{"cron_task_id": bson.M{"$in": bson.A{"a", "b", "missing"}}})
		require.NoError(t, err)
		require.Zero(t, n)
		require.Equal(t, before, read(t, "keep"))
	})
}
