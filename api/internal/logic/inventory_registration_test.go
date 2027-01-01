package logic

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegistrationRevisionAndAudit(t *testing.T) {
	const payload = `{"targetId":"domain:example.com","registrationRevision":0,"registration":{"assetAffiliation":" $memo ","responsiblePerson":" 张三 "}}`
	r := httptest.NewRequest("POST", "/", strings.NewReader(payload))
	r.Header.Set("Content-Type", "application/json")
	var req types.AssetTargetUpdateReq
	require.True(t, middleware.ReadInventoryUpdate(httptest.NewRecorder(), r, &req))
	require.NotNil(t, req.RegistrationRevision)
	require.Zero(t, *req.RegistrationRevision)
	require.Nil(t, req.Labels)
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("independent optimistic revision", func(mt *mtest.T) {
		store := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
		defer store.QueryCache.Stop()
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		store.GetAssetTargetMetaModel()
		mt.ClearMockResponses()
		mt.ClearEvents()
		ctx := context.WithValue(mt.Context(), middleware.UserIdKey, "operator")
		logic := NewAssetTargetUpdateLogic(ctx, store)
		mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}),
			mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0}),
			mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}))
		require.NoError(mt, logic.AssetTargetUpdate(&req))
		stale := req
		stale.RegistrationRevision = new(int64)
		*stale.RegistrationRevision = 3
		var problem *xerr.CodeError
		require.ErrorAs(mt, logic.AssetTargetUpdate(&stale), &problem)
		require.Equal(mt, 409, problem.Code)
		note := "仅更新备注"
		require.NoError(mt, logic.AssetTargetUpdate(&types.AssetTargetUpdateReq{
			TargetId: req.TargetId, Memo: &note, Expected: &model.InventoryDetails{Memo: new(string)},
		}))
		req.Memo = &note
		require.Error(mt, logic.AssetTargetUpdate(&req))
		req.Memo, req.RegistrationRevision = nil, nil
		require.Error(mt, logic.AssetTargetUpdate(&req))

		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 3)
		first := events[0].Command.Lookup("updates", "0").Document()
		require.True(mt, first.Lookup("q", "registration_revision", "$in", "0").Type.String() == "null")
		set := first.Lookup("u", "0", "$set").Document()
		require.Equal(mt, int64(1), set.Lookup("registration_revision").AsInt64())
		merge := set.Lookup("registration", "$mergeObjects").Array()
		require.Equal(mt, "$registration", merge.Index(0).Value().StringValue())
		patch := merge.Index(1).Value().Document().Lookup("$literal").Document()
		require.Equal(mt, "$memo", patch.Lookup("asset_affiliation").StringValue())
		require.Equal(mt, "张三", patch.Lookup("responsible_person").StringValue())
		require.Zero(mt, patch.Lookup("network").Type)
		require.Zero(mt, patch.Lookup("authorization").Type)
		audit := set.Lookup("registration_history", "$concatArrays", "1", "0", "$mergeObjects", "0", "$literal").Document()
		require.Equal(mt, "operator", audit.Lookup("actor_id").StringValue())
		require.Equal(mt, "更新资产登记", audit.Lookup("reason").StringValue())
		require.Equal(mt, patch, audit.Lookup("after").Document())
		require.Positive(mt, audit.Lookup("at").DateTime())
		require.Equal(mt, int64(3), events[1].Command.Lookup("updates", "0", "q", "registration_revision").AsInt64())
		details := events[2].Command.Lookup("updates", "0", "u", "$set").Document()
		require.Equal(mt, note, details.Lookup("memo").StringValue())
		require.Zero(mt, details.Lookup("registration").Type)
		require.Zero(mt, details.Lookup("registration_revision").Type)
	})
}

func TestInventoryExplicitClear(t *testing.T) {
	// Exercise the HTTP decoder as well as the final MongoDB update. A
	// successful response alone cannot distinguish an ignored empty value.
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("omitted_and_empty", func(mt *mtest.T) {
		store := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
		defer store.QueryCache.Stop()
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		store.GetAssetTargetMetaModel()
		mt.ClearMockResponses()
		logic := NewAssetTargetUpdateLogic(mt.Context(), store)
		for _, tc := range []struct {
			body string
			want map[string]string
		}{
			{`"memo":"","expected":{"memo":"old"}`, map[string]string{"memo": ""}},
			{`"colorTag":"","expected":{"colorTag":"old"}`, map[string]string{"color_tag": ""}},
			{`"memo":"","colorTag":"blue","expected":{"memo":"old","colorTag":""}`, map[string]string{"memo": "", "color_tag": "blue"}},
			{`"memo":"old"`, nil},
			{`"memo":"old","expected":{"labels":[]}`, nil},
			{`"memo":"old","expected":{"memo":"","colorTag":""}`, nil},
			{"", nil},
		} {
			mt.ClearEvents()
			payload := `{"targetId":"domain:example.com"`
			if tc.body != "" {
				payload += "," + tc.body
			}
			r := httptest.NewRequest("POST", "/", strings.NewReader(payload+"}"))
			r.Header.Set("Content-Type", "application/json")
			var req types.AssetTargetUpdateReq
			require.True(mt, middleware.ReadInventoryUpdate(httptest.NewRecorder(), r, &req))
			if tc.want == nil {
				require.Error(mt, logic.AssetTargetUpdate(&req))
				require.Empty(mt, mt.GetAllStartedEvents())
				continue
			}
			mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}))
			require.NoError(mt, logic.AssetTargetUpdate(&req), tc.body)
			events := mt.GetAllStartedEvents()
			require.Len(mt, events, 1)
			update := events[0].Command.Lookup("updates", "0").Document()
			require.Equal(mt, "domain:example.com", update.Lookup("q", "_id").StringValue())
			var set bson.M
			require.NoError(mt, bson.Unmarshal(update.Lookup("u", "$set").Document(), &set))
			delete(set, "update_time")
			require.Len(mt, set, len(tc.want))
			for field, value := range tc.want {
				require.Equal(mt, value, set[field], tc.body)
			}
		}
	})
}

func TestOptionalRegistrationFields(t *testing.T) {
	for _, tc := range []struct {
		body string
		want types.InventoryRegistration
	}{
		{`{}`, types.InventoryRegistration{}},
		{`{"assetAffiliation":"","responsiblePerson":""}`, types.InventoryRegistration{}},
		{`{"assetAffiliation":"研发部"}`, types.InventoryRegistration{AssetAffiliation: "研发部"}},
		{`{"responsiblePerson":"李四"}`, types.InventoryRegistration{ResponsiblePerson: "李四"}},
	} {
		payload := `{"targetId":"domain:example.com","registrationRevision":1,"registration":` + tc.body + `}`
		r := httptest.NewRequest("POST", "/", strings.NewReader(payload))
		r.Header.Set("Content-Type", "application/json")
		var req types.AssetTargetUpdateReq
		require.True(t, middleware.ReadInventoryUpdate(httptest.NewRecorder(), r, &req))
		require.Equal(t, &tc.want, req.Registration)
	}
}

func TestManualImportBusinessLinkMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	store := &svc.ServiceContext{MongoDB: db, QueryCache: cache.NewLocalCache(time.Minute),
		UserModel: model.NewUserModel(db), OrganizationModel: model.NewOrganizationModel(db)}
	defer store.QueryCache.Stop()
	user, org, task := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
	_, err := db.Collection(model.UserCollection).InsertOne(ctx, model.User{Id: user, Role: model.RoleSuperadmin, Status: model.StatusEnable})
	require.NoError(t, err)
	_, err = db.Collection("organization").InsertOne(ctx, model.Organization{Id: org, Status: model.StatusEnable})
	require.NoError(t, err)
	_, err = db.Collection("maintask").InsertOne(ctx, model.MainTask{Id: task, OrgId: org.Hex()})
	require.NoError(t, err)
	ctx = context.WithValue(ctx, middleware.UserIdKey, user.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
	resp, err := NewAssetImportLogic(ctx, store).AssetImport(&types.AssetImportReq{OrgId: org.Hex(), TaskId: task.Hex(),
		Targets: []string{"one.example.com", "one.example.com", "invalid.example:99999"}})
	require.NoError(t, err)
	require.Equal(t, 207, resp.Code, resp.Msg)
	require.Equal(t, []int{3, 1, 1, 1}, []int{resp.Total, resp.NewCount, resp.SkipCount, resp.ErrorCount})
	require.Len(t, resp.Rows, 3)
	require.Len(t, resp.AssetIds, 1)
	for i, status := range []string{"created", "skipped", "failed"} {
		require.Equal(t, i, resp.Rows[i].Index)
		require.Equal(t, status, resp.Rows[i].Status)
	}
	require.NotEmpty(t, resp.Rows[2].Message)
	for _, name := range []string{"asset", "asset_history"} {
		c := db.Collection(name)
		n, err := c.CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.EqualValues(t, 1, n)
		doc, err := c.FindOne(ctx, bson.M{}).Raw()
		require.NoError(t, err)
		require.Equal(t, task.Hex(), doc.Lookup("business_task_id").StringValue())
		require.Empty(t, doc.Lookup("taskId").StringValue())
		if name == "asset" {
			require.Equal(t, resp.AssetIds[0], doc.Lookup("_id").ObjectID().Hex())
			require.Zero(t, doc.Lookup("pending_import").Type)
		} else {
			require.Equal(t, resp.AssetIds[0], doc.Lookup("assetId").StringValue())
		}
	}
}

func TestIncompleteImportReceipt(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, mode := range []string{"missing id", "missing first history", "different first history"} {
		monitor := &event.CommandMonitor{}
		opts := mtest.NewOptions().ClientOptions(options.Client().SetMonitor(monitor))
		mt.RunOpts(mode, opts, func(mt *mtest.T) {
			attempts := 0
			monitor.Started = func(_ context.Context, evt *event.CommandStartedEvent) {
				switch evt.CommandName {
				case "createIndexes", "endSessions":
					mt.AddMockResponses(mtest.CreateSuccessResponse())
				case "findAndModify":
					attempts++
					id := evt.Command.Lookup("update", "$setOnInsert", "_id").ObjectID()
					row := bson.M{"source": "import"}
					if mode != "missing id" {
						row["_id"] = id
					}
					if mode == "different first history" {
						row["pending_import"] = model.AssetHistory{Id: primitive.NewObjectID(), AssetId: id.Hex(), Source: "import"}
					}
					mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "value", Value: row}))
				default:
					mt.Errorf("unexpected command %s", evt.CommandName)
				}
			}
			store := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
			defer store.QueryCache.Stop()
			resp, err := NewAssetImportLogic(mt.Context(), store).AssetImport(&types.AssetImportReq{Targets: []string{"record.invalid:443"}})
			require.NoError(mt, err)
			require.Equal(mt, 1, attempts)
			require.Equal(mt, 422, resp.Code)
			require.Empty(mt, resp.AssetIds)
			require.Equal(mt, 1, resp.ErrorCount)
			require.Equal(mt, "failed", resp.Rows[0].Status)
		})
	}
}

func TestManualImportBusinessLink(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	monitor := &event.CommandMonitor{}
	opts := mtest.NewOptions().ClientOptions(options.Client().SetMonitor(monitor))
	mt.RunOpts("link retained on inventory and history without assessment ID", opts, func(mt *mtest.T) {
		store := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute),
			UserModel: model.NewUserModel(mt.DB), OrganizationModel: model.NewOrganizationModel(mt.DB)}
		defer store.QueryCache.Stop()
		ok := mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1})
		mt.AddMockResponses(ok, ok, ok)
		store.GetAssetTargetMetaModel()
		store.GetAssetModel()
		store.GetMainTaskModel()
		mt.ClearMockResponses()
		mt.ClearEvents()
		role := model.RoleSuperadmin
		user, org, task := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
		ctx := context.WithValue(mt.Context(), middleware.UserIdKey, user.Hex())
		ctx = context.WithValue(ctx, middleware.RoleKey, role)
		mt.AddMockResponses(
			mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch, bson.D{{Key: "_id", Value: user}, {Key: "role", Value: role}, {Key: "status", Value: model.StatusEnable}}),
			mtest.CreateCursorResponse(0, "test.organization", mtest.FirstBatch, bson.D{{Key: "_id", Value: org}, {Key: "status", Value: model.StatusEnable}}),
			mtest.CreateCursorResponse(0, "test.maintask", mtest.FirstBatch, bson.D{{Key: "_id", Value: task}, {Key: "org_id", Value: org.Hex()}}),
			ok, // createIndexes
		)
		// 首次原子写入返回该请求生成的编号和历史，重复提交返回同一编号及已清除的待补标记。
		var first primitive.ObjectID
		monitor.Started = func(_ context.Context, evt *event.CommandStartedEvent) {
			if evt.CommandName == "update" && evt.Command.Lookup("update").StringValue() == "organization" {
				mt.AddMockResponses(ok)
				return
			}
			if evt.CommandName != "findAndModify" {
				return
			}
			if first.IsZero() {
				doc := evt.Command.Lookup("update", "$setOnInsert").Document()
				first = doc.Lookup("_id").ObjectID()
				mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "value", Value: doc}), ok, ok, ok)
			} else {
				mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "value", Value: bson.M{"_id": first, "source": "import"}}))
			}
		}
		logic := NewAssetImportLogic(ctx, store)
		resp, err := logic.AssetImport(&types.AssetImportReq{OrgId: org.Hex(), TaskId: task.Hex(),
			Targets: []string{"one.example.com", "one.example.com", "invalid.example:99999"}})
		require.NoError(mt, err)
		require.Equal(mt, 207, resp.Code, resp.Msg)
		require.Equal(mt, []int{3, 1, 1, 1}, []int{resp.Total, resp.NewCount, resp.SkipCount, resp.ErrorCount})
		require.Equal(mt, "created", resp.Rows[0].Status)
		require.Equal(mt, "skipped", resp.Rows[1].Status)
		require.Equal(mt, "failed", resp.Rows[2].Status)
		require.Equal(mt, 2, resp.Rows[2].Index)
		require.NotEmpty(mt, resp.Rows[2].Message)
		require.False(mt, first.IsZero())
		require.Equal(mt, []string{first.Hex()}, resp.AssetIds)
		var written []string
		var attempts int
		var reservation, candidate primitive.ObjectID
		var reserved bson.Raw
		for _, evt := range mt.GetAllStartedEvents() {
			var doc bson.Raw
			switch evt.CommandName {
			case "update":
				if evt.Command.Lookup("update").StringValue() != "organization" {
					continue
				}
				change := evt.Command.Lookup("updates", "0").Document()
				require.Equal(mt, org, change.Lookup("q", "_id", "$in", "0").ObjectID())
				if marker, ok := change.Lookup("u", "$push", "pending_grants").DocumentOK(); ok {
					require.True(mt, reservation.IsZero())
					require.Equal(mt, "asset", marker.Lookup("collection").StringValue())
					reserved = marker
					reservation = marker.Lookup("id").ObjectID()
					candidate = marker.Lookup("target").ObjectID()
					require.False(mt, reservation.IsZero())
					require.False(mt, candidate.IsZero())
				} else {
					require.False(mt, reservation.IsZero())
					require.True(mt, candidate.IsZero())
					require.Equal(mt, reserved, change.Lookup("q", "pending_grants", "$eq").Document())
					require.Equal(mt, reserved, change.Lookup("u", "$pullAll", "pending_grants", "0").Document())
					require.Equal(mt, reservation, change.Lookup("u", "$set", "grant_revision").ObjectID())
					reservation = primitive.NilObjectID
				}
				continue
			case "findAndModify":
				attempts++
				collection := evt.Command.Lookup("findAndModify").StringValue()
				require.Equal(mt, "asset", collection)
				require.True(mt, evt.Command.Lookup("upsert").Boolean())
				require.True(mt, evt.Command.Lookup("new").Boolean())
				doc = evt.Command.Lookup("update", "$setOnInsert").Document()
				require.Equal(mt, candidate, doc.Lookup("_id").ObjectID())
				candidate = primitive.NilObjectID
				if doc.Lookup("_id").ObjectID() == first {
					written = append(written, collection)
				}
			case "insert":
				written = append(written, evt.Command.Lookup("insert").StringValue())
				doc = evt.Command.Lookup("documents", "0").Document()
				require.Equal(mt, first.Hex(), doc.Lookup("assetId").StringValue())
			default:
				continue
			}
			require.Equal(mt, task.Hex(), doc.Lookup("business_task_id").StringValue())
			require.Empty(mt, doc.Lookup("taskId").StringValue())
		}
		require.Equal(mt, 2, attempts)
		require.True(mt, reservation.IsZero())
		require.Equal(mt, []string{"asset", "asset_history"}, written)
		failed, err := logic.AssetImport(&types.AssetImportReq{Targets: []string{"invalid.example:99999"}})
		require.NoError(mt, err)
		require.Equal(mt, 422, failed.Code)
		require.Equal(mt, 1, failed.ErrorCount)
	})
}
