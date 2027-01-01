package logic

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestOrgManagementValidation(t *testing.T) {
	for _, name := range []string{"Team A", "team  a", "Ｔｅａｍ　Ａ", " Team A "} {
		require.Equal(t, "team a", model.OrganizationNameKey(name))
	}
	for _, r := range "<>\"';\\%!" {
		_, err := validateOrgName("组织" + string(r))
		require.ErrorContains(t, err, "不支持字符")
		require.NotContains(t, err.Error(), "code")
	}
	svcCtx := &svc.ServiceContext{}
	save := NewOrganizationSaveLogic(t.Context(), svcCtx)
	for _, req := range []*types.OrganizationSaveReq{
		{Name: "ok", Status: "archived1"}, {Name: "ok", Id: "bad"}, {Name: "ok", Id: strings.Repeat("0", 24)},
	} {
		resp, err := save.OrganizationSave(req)
		require.NoError(t, err)
		require.Equal(t, 400, resp.Code)
	}
	status, err := NewOrganizationUpdateStatusLogic(t.Context(), svcCtx).OrganizationUpdateStatus(&types.OrganizationUpdateStatusReq{Id: "invalid", Status: "disable"})
	require.NoError(t, err)
	require.Equal(t, 400, status.Code)
}

func TestOrgManagementCursorErrors(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	first := func(name string) bson.D {
		return mtest.CreateCursorResponse(17, "test.organization", mtest.FirstBatch, bson.D{{Key: "name", Value: name}})
	}
	failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private-fixture-error"})
	mt.Run("incomplete page", func(mt *mtest.T) {
		mt.AddMockResponses(first("Team A"), failure, mtest.CreateSuccessResponse())
		list, err := model.NewOrganizationModel(mt.DB).Find(mt.Context(), bson.M{}, 1, 10)
		require.Error(mt, err)
		require.Nil(mt, list)
		events := mt.GetAllStartedEvents()
		require.GreaterOrEqual(mt, len(events), 2)
		require.Equal(mt, "getMore", events[1].CommandName)
	})
	for _, tc := range []struct {
		name, firstName string
		replies         []bson.D
		code            int
		commands        []string
	}{
		{"duplicate", "Team A", []bson.D{mtest.CreateSuccessResponse()}, 409, []string{"createIndexes", "find", "killCursors"}},
		{"cleanup failed", "Team A", []bson.D{failure}, 409, []string{"createIndexes", "find", "killCursors"}},
		{"read interrupted", "Another", []bson.D{failure, mtest.CreateSuccessResponse()}, 500, []string{"createIndexes", "find", "getMore", "killCursors"}},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			var logs bytes.Buffer
			original := logx.Reset()
			defer logx.SetWriter(original)
			logx.SetWriter(logx.NewWriter(&logs))
			mt.AddMockResponses(mtest.CreateSuccessResponse(), first(tc.firstName))
			mt.AddMockResponses(tc.replies...)
			s := &svc.ServiceContext{OrganizationModel: model.NewOrganizationModel(mt.DB)}
			result, err := NewOrganizationSaveLogic(mt.Context(), s).OrganizationSave(&types.OrganizationSaveReq{Name: "TEAM　ａ"})
			require.NoError(mt, err)
			require.Equal(mt, tc.code, result.Code)
			require.NotContains(mt, result.Msg, "private-fixture-error")
			require.NotContains(mt, logs.String(), "private-fixture-error")
			require.Equal(mt, tc.name == "cleanup failed", strings.Contains(logs.String(), "organization name cursor close failed"))
			var commands []string
			for _, event := range mt.GetAllStartedEvents() {
				commands = append(commands, event.CommandName)
			}
			require.Equal(mt, tc.commands, commands)
		})
	}
}

func TestOrgManagementWriteGuards(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	id := primitive.NewObjectID()
	org := bson.D{{Key: "_id", Value: id}, {Key: "name", Value: "Team A"}, {Key: "revision", Value: "read-version"}, {Key: "status", Value: "disable"}}
	store := func(mt *mtest.T) *svc.ServiceContext {
		return &svc.ServiceContext{OrganizationModel: model.NewOrganizationModel(mt.DB), QueryCache: cache.NewLocalCache(time.Minute)}
	}
	mt.Run("normalized duplicate", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateSuccessResponse(), reportCursor("organization", org))
		result, err := NewOrganizationSaveLogic(mt.Context(), store(mt)).OrganizationSave(&types.OrganizationSaveReq{Name: "TEAM　ａ"})
		require.NoError(mt, err)
		require.Equal(mt, 409, result.Code)
		require.Contains(mt, result.Msg, "名称已存在")
		require.Len(mt, mt.GetAllStartedEvents(), 2)
		require.Equal(mt, "createIndexes", mt.GetAllStartedEvents()[0].CommandName)
		require.True(mt, mt.GetAllStartedEvents()[0].Command.Lookup("indexes", "0", "unique").Boolean())
	})
	mt.Run("two stale saves", func(mt *mtest.T) {
		saver := NewOrganizationSaveLogic(mt.Context(), store(mt))
		req := &types.OrganizationSaveReq{Id: id.Hex(), Name: "Team A", Description: new("edit"), Revision: "old-version"}
		mt.AddMockResponses(reportCursor("organization", org), reportCursor("organization", org), mtest.CreateSuccessResponse(bson.E{Key: "n", Value: int32(0)}))
		stale, err := saver.OrganizationSave(req)
		require.NoError(mt, err)
		require.Equal(mt, 409, stale.Code)
		require.Len(mt, mt.GetAllStartedEvents(), 1)
		req.Revision = "read-version"
		raced, err := saver.OrganizationSave(req)
		require.NoError(mt, err)
		require.Equal(mt, 409, raced.Code)
		update := mt.GetAllStartedEvents()[2].Command.Lookup("updates", "0").Document()
		require.Equal(mt, "read-version", update.Lookup("q", "revision").StringValue())
		require.NotEmpty(mt, update.Lookup("u", "$set", "revision").StringValue())
		_, err = update.LookupErr("u", "$set", "status")
		require.Error(mt, err)
	})
	mt.Run("legacy record", func(mt *mtest.T) {
		existing := bson.D{{Key: "_id", Value: id}, {Key: "name", Value: "Team A"}}
		mt.AddMockResponses(reportCursor("organization", existing), mtest.CreateSuccessResponse(bson.E{Key: "n", Value: int32(1)}))
		result, err := NewOrganizationUpdateStatusLogic(mt.Context(), store(mt)).OrganizationUpdateStatus(&types.OrganizationUpdateStatusReq{Id: id.Hex(), Status: "disable", Revision: "initial"})
		require.NoError(mt, err)
		require.Zero(mt, result.Code)
		update := mt.GetAllStartedEvents()[1].Command.Lookup("updates", "0").Document()
		require.Equal(mt, "", update.Lookup("q", "revision", "$in", "1").StringValue())
		require.Equal(mt, "disable", update.Lookup("u", "$set", "status").StringValue())
	})
	for _, tc := range []struct {
		name  string
		count int
		code  int
	}{{"references", 2, 409}, {"not referenced", 0, 0}} {
		mt.Run(tc.name, func(mt *mtest.T) {
			mt.AddMockResponses(reportCursor("organization", org))
			names := []string{"asset", "maintask", "cron_task", "asset_history", "user_tokens", model.MCPServices}
			for i, name := range names {
				n := 0
				if i == 1 {
					n = tc.count
				}
				mt.AddMockResponses(reportCursor(name, bson.D{{Key: "n", Value: n}}))
			}
			mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: int32(1)}))
			result, err := NewOrganizationDeleteLogic(mt.Context(), store(mt)).OrganizationDelete(&types.OrganizationDeleteReq{Id: id.Hex(), ConfirmName: "Team A", Revision: "read-version"})
			require.NoError(mt, err)
			require.Equal(mt, tc.code, result.Code)
			events := mt.GetAllStartedEvents()
			last := events[len(events)-1]
			if tc.count > 0 {
				require.Equal(mt, "aggregate", last.CommandName)
			} else {
				require.Equal(mt, "delete", last.CommandName)
				q := last.Command.Lookup("deletes", "0", "q").Document()
				require.Equal(mt, "read-version", q.Lookup("revision").StringValue())
				require.Equal(mt, "Team A", q.Lookup("name").StringValue())
			}
		})
	}
	mt.Run("missing count", func(mt *mtest.T) {
		mt.AddMockResponses(reportCursor("organization", org), mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "unavailable"}))
		result, err := NewOrganizationDeleteLogic(mt.Context(), store(mt)).OrganizationDelete(&types.OrganizationDeleteReq{Id: id.Hex(), ConfirmName: "Team A", Revision: "read-version"})
		require.NoError(mt, err)
		require.Equal(mt, 500, result.Code)
		require.Len(mt, mt.GetAllStartedEvents(), 2)
	})
	mt.Run("service count unavailable after all other counts were zero", func(mt *mtest.T) {
		s := store(mt)
		mt.Cleanup(s.QueryCache.Stop)
		mt.AddMockResponses(reportCursor("organization", org))
		for _, name := range []string{"asset", "maintask", "cron_task", "asset_history", "user_tokens"} {
			mt.AddMockResponses(reportCursor(name, bson.D{{Key: "n", Value: 0}}))
		}
		mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "unavailable"}))
		result, err := NewOrganizationDeleteLogic(mt.Context(), s).OrganizationDelete(&types.OrganizationDeleteReq{
			Id: id.Hex(), ConfirmName: "Team A", Revision: "read-version",
		})
		require.NoError(mt, err)
		require.Equal(mt, 500, result.Code)
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 7)
		require.Equal(mt, model.MCPServices, events[6].Command.Lookup("aggregate").StringValue())
	})
}

func TestOrgManagementMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	s := &svc.ServiceContext{OrganizationModel: model.NewOrganizationModel(db), QueryCache: cache.NewLocalCache(time.Minute)}
	t.Cleanup(s.QueryCache.Stop)
	save := NewOrganizationSaveLogic(ctx, s)
	create := func(name string) int {
		result, err := save.OrganizationSave(&types.OrganizationSaveReq{Name: name})
		require.NoError(t, err)
		return result.Code
	}
	require.Zero(t, create("Team A"))
	require.Equal(t, 409, create("Ｔｅａｍ　Ａ"))
	list, err := s.OrganizationModel.Find(ctx, bson.M{}, 1, 10)
	require.NoError(t, err)
	require.Len(t, list, 1)
	item := list[0]
	require.NotEmpty(t, item.Revision)
	id := item.Id.Hex()
	type reply struct {
		result *types.OrganizationWriteResp
		err    error
	}
	results := make(chan reply, 2)
	for _, desc := range []string{"first", "second"} {
		go func() {
			result, err := NewOrganizationSaveLogic(ctx, s).OrganizationSave(&types.OrganizationSaveReq{Id: id, Name: item.Name, Description: &desc, Revision: item.Revision})
			results <- reply{result, err}
		}()
	}
	codes := []int{}
	for range 2 {
		got := <-results
		require.NoError(t, got.err)
		codes = append(codes, got.result.Code)
	}
	require.ElementsMatch(t, []int{0, 409}, codes)
	latest, err := s.OrganizationModel.FindById(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, latest)
	require.NotEqual(t, item.Revision, latest.Revision)
	remove := func(name, revision string) int {
		result, err := NewOrganizationDeleteLogic(ctx, s).OrganizationDelete(&types.OrganizationDeleteReq{Id: id, ConfirmName: name, Revision: revision})
		require.NoError(t, err)
		return result.Code
	}
	require.Equal(t, 409, remove(item.Name, item.Revision))
	require.Equal(t, 400, remove("other", latest.Revision))
	for _, collection := range []string{"asset", "maintask", "cron_task", "asset_history", "user_tokens"} {
		record := bson.M{"org_id": id}
		if collection == "user_tokens" {
			record = bson.M{"mcp_org_ids": bson.A{id}}
		}
		bucket := db.Collection(collection)
		row, err := bucket.InsertOne(ctx, record)
		require.NoError(t, err)
		require.Equal(t, 409, remove(item.Name, latest.Revision), collection)
		_, err = bucket.DeleteOne(ctx, bson.M{"_id": row.InsertedID})
		require.NoError(t, err)
	}
	// A draft and its current release belong to the same service. Historical
	// release records remain available without keeping a deleted grant alive.
	spec := bson.M{"org_ids": bson.A{id}}
	for _, record := range []bson.M{{"draft": spec}, {"live": spec}, {"draft": spec, "live": spec}} {
		bucket := db.Collection(model.MCPServices)
		row, err := bucket.InsertOne(ctx, record)
		require.NoError(t, err)
		refs, err := s.OrganizationModel.ReferenceCounts(ctx, latest)
		require.NoError(t, err)
		require.EqualValues(t, 1, refs["services"])
		require.Equal(t, 409, remove(item.Name, latest.Revision))
		_, err = bucket.DeleteOne(ctx, bson.M{"_id": row.InsertedID})
		require.NoError(t, err)
	}
	_, err = db.Collection(model.MCPServices).InsertOne(ctx, bson.M{"history": bson.A{spec}})
	require.NoError(t, err)
	require.Zero(t, remove(item.Name, latest.Revision))
	latest, err = s.OrganizationModel.FindById(ctx, id)
	require.NoError(t, err)
	require.Nil(t, latest)

	t.Run("API grant and overlapping legacy references count once per token", func(t *testing.T) {
		org := &model.Organization{Name: "Grant owner"}
		require.NoError(t, s.OrganizationModel.Insert(ctx, org))
		req := &types.OrganizationDeleteReq{Id: org.Id.Hex(), ConfirmName: org.Name, Revision: org.EditRevision()}
		grant := &model.APIGrant{OrgIDs: []string{req.Id}, Routes: []string{"POST /api/v1/organization/list"}}
		tokens := db.Collection("user_tokens")
		for _, legacy := range [][]string{nil, {req.Id}} {
			row, err := tokens.InsertOne(ctx, model.UserToken{Status: model.StatusEnable, APIGrant: grant, MCPOrgIDs: legacy})
			require.NoError(t, err)
			refs, err := s.OrganizationModel.ReferenceCounts(ctx, org)
			require.NoError(t, err)
			require.EqualValues(t, 1, refs["tokens"])
			res, err := NewOrganizationDeleteLogic(ctx, s).OrganizationDelete(req)
			require.NoError(t, err)
			require.Equal(t, 409, res.Code)
			_, err = tokens.DeleteOne(ctx, bson.M{"_id": row.InsertedID})
			require.NoError(t, err)
		}
		res, err := NewOrganizationDeleteLogic(ctx, s).OrganizationDelete(req)
		require.NoError(t, err)
		require.Zero(t, res.Code)
	})

	t.Run("paused service protects current grant but history cannot restore a deleted organization", func(t *testing.T) {
		original, replacement := &model.Organization{Name: "Original"}, &model.Organization{Name: "Replacement"}
		require.NoError(t, s.OrganizationModel.Insert(ctx, original))
		require.NoError(t, s.OrganizationModel.Insert(ctx, replacement))
		actor := &model.User{Id: primitive.NewObjectID(), Role: model.RoleSuperadmin, Status: model.StatusEnable}
		adminCtx := context.WithValue(ctx, middleware.UserIdKey, actor.Id.Hex())
		store := &svc.ServiceContext{MongoDB: db, OrganizationModel: s.OrganizationModel}
		var serviceID string
		var revision int64
		change := func(operation string, draft *model.MCPServiceSpec) *model.MCPService {
			t.Helper()
			res, err := ChangeMCPService(adminCtx, store, actor, MCPServiceChange{
				ID: serviceID, Revision: &revision, Operation: operation, Draft: draft,
			})
			require.NoError(t, err)
			require.Zero(t, res.Code)
			require.NotNil(t, res.Service)
			serviceID, revision = res.Service.ID.Hex(), res.Service.Revision
			return res.Service
		}
		spec := func(org *model.Organization) *model.MCPServiceSpec {
			return &model.MCPServiceSpec{Name: "Fixture", OrgIDs: []string{org.Id.Hex()}, AllowedTools: []string{"list_projects"}}
		}
		check := func(want int64, code int) {
			t.Helper()
			refs, err := s.OrganizationModel.ReferenceCounts(ctx, original)
			require.NoError(t, err)
			require.Equal(t, want, refs["services"])
			res, err := NewOrganizationDeleteLogic(ctx, s).OrganizationDelete(&types.OrganizationDeleteReq{
				Id: original.Id.Hex(), ConfirmName: original.Name, Revision: original.EditRevision(),
			})
			require.NoError(t, err)
			require.Equal(t, code, res.Code)
		}
		change("save", spec(original))
		change("publish", nil)
		require.False(t, change("pause", nil).Enabled)
		check(1, 409)
		change("save", spec(replacement))
		check(1, 409) // the draft changed, the paused release still refers to the original
		next := change("publish", nil)
		require.False(t, next.Enabled)
		require.Len(t, next.History, 1)
		check(0, 0)
		res, err := ChangeMCPService(adminCtx, store, actor, MCPServiceChange{
			ID: serviceID, Revision: &revision, Operation: "rollback", Version: next.History[0].Version,
		})
		require.NoError(t, err)
		require.Equal(t, 400, res.Code)
		require.Contains(t, res.Msg, "组织不可用")
		after, err := model.ReadMCPService(ctx, db, serviceID)
		require.NoError(t, err)
		require.NotNil(t, after)
		require.Equal(t, revision, after.Revision)
		require.Equal(t, next.Live, after.Live)
		require.Equal(t, next.History, after.History)
	})
}
