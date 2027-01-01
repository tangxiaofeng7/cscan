package logic

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestMCPClientAccessAndVersion(t *testing.T) {
	actor := &model.User{Id: primitive.NewObjectID(), Status: model.StatusEnable, Role: "admin"}
	ctx := context.WithValue(context.Background(), middleware.UserIdKey, actor.Id.Hex())
	require.True(t, mcpAdmin(ctx, actor))
	require.Equal(t, bson.M{"user_id": actor.Id, "scopes": bson.A{model.MCPScope}}, MCPClientFilter(actor))
	require.False(t, mcpAdmin(context.WithValue(ctx, middleware.TokenIdKey, "pat"), actor))
	require.False(t, mcpAdmin(context.Background(), actor))
	for _, id := range []string{"invalid", primitive.NilObjectID.Hex(), strings.Repeat("A", 24)} {
		result, err := ListMCPClients(ctx, nil, actor, MCPClientsRequest{OrgID: id})
		require.NoError(t, err)
		require.Equal(t, 400, result.Code)
	}
	actor.Role = "superadmin"
	require.Equal(t, bson.M{"scopes": bson.A{model.MCPScope}}, MCPClientFilter(actor))
	actor.Status = model.StatusDisable
	require.False(t, mcpAdmin(ctx, actor))
	actor.Status, actor.Role = model.StatusEnable, "custom"
	require.False(t, mcpAdmin(ctx, actor))
	require.Equal(t, MCPClientFilter(nil), MCPClientFilter(actor))

	var change MCPClientChange
	require.NoError(t, json.Unmarshal([]byte(`{"status":"disable"}`), &change))
	require.Nil(t, change.Revision)
	require.NoError(t, json.Unmarshal([]byte(`{"status":"disable","revision":0}`), &change))
	require.NotNil(t, change.Revision)
	require.Zero(t, *change.Revision)
}

func testClientStore(mt *mtest.T) *svc.ServiceContext {
	mt.AddMockResponses(mtest.CreateSuccessResponse())
	store := &svc.ServiceContext{
		MongoDB: mt.DB, UserTokenModel: model.NewUserTokenModel(mt.DB),
		UserModel: model.NewUserModel(mt.DB), OrganizationModel: model.NewOrganizationModel(mt.DB),
		RoleModel: model.NewRoleModel(mt.DB),
	}
	// The model ensures its unique index once per process.
	mt.ClearMockResponses()
	mt.ClearEvents()
	return store
}

func assertClientAudit(mt *mtest.T, action, outcome string, actor primitive.ObjectID) {
	events := mt.GetAllStartedEvents()
	require.NotEmpty(mt, events)
	last := events[len(events)-1].Command
	require.Equal(mt, "mcp_audit", last.Lookup("insert").StringValue())
	row := last.Lookup("documents", "0").Document()
	require.Equal(mt, action, row.Lookup("action").StringValue())
	require.Equal(mt, outcome, row.Lookup("outcome").StringValue())
	require.Equal(mt, actor.Hex(), row.Lookup("actor_id").StringValue())
	require.NotContains(mt, row.String(), "token_hash")
	require.NotContains(mt, row.String(), model.PATPrefix)
}

func TestMCPClientStorage(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	owner, token, org := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
	user := &model.User{Id: owner, Username: "owner", Role: "admin", Status: model.StatusEnable}
	ctx := context.WithValue(context.Background(), middleware.UserIdKey, owner.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleAdmin)
	pat := context.WithValue(ctx, middleware.TokenIdKey, primitive.NewObjectID().Hex())
	cursor := func(coll string, rows ...bson.D) bson.D {
		return mtest.CreateCursorResponse(0, "test."+coll, mtest.FirstBatch, rows...)
	}
	count := func(n int) bson.D { return cursor("count", bson.D{{Key: "n", Value: n}}) }
	write := func(n int) bson.D {
		return mtest.CreateSuccessResponse(bson.E{Key: "n", Value: n}, bson.E{Key: "nModified", Value: n})
	}
	acct := bson.D{{Key: "_id", Value: owner}, {Key: "username", Value: "owner"}, {Key: "role", Value: "admin"}, {Key: "status", Value: "enable"}}
	menu := func(paths ...string) bson.D {
		return cursor("role", bson.D{{Key: "name", Value: model.RoleAdmin}, {Key: "menu_paths", Value: paths}})
	}
	otherOrg := primitive.NewObjectID().Hex()
	snapshot := model.LegacyMCPGrant(model.MCPConfig{AllowedTools: []string{"list_projects"}}, nil, []string{org.Hex(), otherOrg})
	doc := bson.D{
		{Key: "_id", Value: token}, {Key: "user_id", Value: owner}, {Key: "name", Value: "client"},
		{Key: "mcp_grant", Value: snapshot},
		{Key: "scopes", Value: bson.A{model.MCPScope}}, {Key: "mcp_org_ids", Value: bson.A{org.Hex()}},
		{Key: "status", Value: "disable"}, {Key: "token_hash", Value: "never-return-this"},
		{Key: "last_used_at", Value: time.Unix(100, 0)}, {Key: "create_time", Value: time.Unix(10, 0)},
	}
	zero := int64(0)
	mt.Run("revoked session cannot enable or change grants", func(mt *mtest.T) {
		s := testClientStore(mt)
		row := append(doc, bson.E{Key: "session_version", Value: int64(1)})
		for _, action := range []string{"client.enable", "client.scope"} {
			mt.AddMockResponses(cursor("user_tokens", row), write(1))
			change := MCPClientChange{ID: token.Hex(), Revision: &zero}
			if action == "client.enable" {
				change.Status = model.StatusEnable
			} else {
				change.MCPOrgIDs = []string{org.Hex()}
			}
			result := changeMCPClient(ctx, s, user, change, action, nil)
			require.Equal(mt, 403, result.Code)
			assertClientAudit(mt, action, "denied", owner)
		}
		for _, event := range mt.GetAllStartedEvents() {
			require.NotEqual(mt, "update", event.CommandName)
		}
	})
	mt.Run("page uses an exact scope and does not expose credentials", func(mt *mtest.T) {
		s := testClientStore(mt)
		mt.AddMockResponses(count(1), count(3), cursor("user_tokens", doc), cursor("user", acct), cursor("organization"))
		out, err := ListMCPClients(ctx, s, user, MCPClientsRequest{OrgID: org.Hex(), Keyword: "client.*"})
		require.NoError(mt, err)
		require.Zero(mt, out.Code)
		require.EqualValues(mt, 3, out.Used)
		require.Equal(mt, model.MaxTokensPerUser, out.Limit)
		require.Len(mt, out.List, 1)
		item := out.List[0]
		require.Equal(mt, "owner", item.Owner)
		require.True(mt, item.CanEdit)
		require.Zero(mt, item.Revision)
		require.EqualValues(mt, 100, item.LastUsedAt)
		require.Equal(mt, []MCPClientOrganization{{ID: org.Hex(), Status: "disable"}}, item.Organizations)
		raw, err := json.Marshal(out)
		require.NoError(mt, err)
		require.NotContains(mt, string(raw), "never-return-this")
		query := mt.GetAllStartedEvents()[2].Command
		require.Equal(mt, owner, query.Lookup("filter", "user_id").ObjectID())
		require.Equal(mt, org.Hex(), query.Lookup("filter", "mcp_org_ids").StringValue())
		require.Equal(mt, model.MCPScope, query.Lookup("filter", "scopes", "0").StringValue())
		pattern, _ := query.Lookup("filter", "$or", "0", "name").Regex()
		require.Equal(mt, `client\.\*`, pattern)
		require.Zero(mt, query.Lookup("projection", "token_hash").AsInt64())
	})
	mt.Run("profile enable compares the snapshot, not usage timestamps", func(mt *mtest.T) {
		s := testClientStore(mt)
		expires := time.Now().Add(time.Hour)
		row := append(doc, bson.E{Key: "expires_at", Value: expires})
		mt.AddMockResponses(cursor("user_tokens", row), cursor("user", acct), menu("/settings-mcp"), count(1), cursor("user_tokens"),
			write(1), write(1), write(1), write(1))
		resp, err := NewUserProfileLogic(ctx, s).UserTokenSetStatus(&types.UserTokenSetStatusReq{Id: token.Hex(), Status: "enable"})
		require.NoError(mt, err)
		require.Zero(mt, resp.Code)
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 9)
		require.Equal(mt, "organization", events[5].Command.Lookup("update").StringValue())
		reserve := events[5].Command.Lookup("updates", "0").Document()
		require.Equal(mt, "$status", reserve.Lookup("q", "$expr", "$eq", "0").StringValue())
		require.Equal(mt, model.StatusEnable, reserve.Lookup("q", "$expr", "$eq", "1").StringValue())
		require.Equal(mt, org, reserve.Lookup("q", "_id", "$in", "0").ObjectID())
		marker := reserve.Lookup("u", "$push", "pending_grants").Document()
		require.Equal(mt, token, marker.Lookup("target").ObjectID())
		require.Equal(mt, "user_tokens", events[6].Command.Lookup("update").StringValue())
		require.Equal(mt, "organization", events[7].Command.Lookup("update").StringValue())
		release := events[7].Command.Lookup("updates", "0").Document()
		require.Equal(mt, marker, release.Lookup("q", "pending_grants", "$eq").Document())
		require.Equal(mt, marker, release.Lookup("u", "$pullAll", "pending_grants", "0").Document())
		update := events[6].Command.Lookup("updates", "0").Document()
		require.EqualValues(mt, 1, update.Lookup("u", "$set", "quota_slot").AsInt64())
		q := update.Lookup("q").Document()
		require.Equal(mt, owner, q.Lookup("user_id").ObjectID())
		require.Equal(mt, "disable", q.Lookup("status").StringValue())
		require.Equal(mt, org.Hex(), q.Lookup("mcp_org_ids", "0").StringValue())
		require.False(mt, q.Lookup("$or", "1", "mcp_revision", "$exists").Boolean())
		require.Equal(mt, "$$NOW", q.Lookup("$expr", "$gt", "1").StringValue())
		require.NotContains(mt, q.String(), "update_time")
		require.EqualValues(mt, 1, update.Lookup("u", "$inc", "mcp_revision").AsInt64())
		assertClientAudit(mt, "client.enable", "success", owner)
	})
	mt.Run("racing scope change cannot replace a newer grant", func(mt *mtest.T) {
		s := testClientStore(mt)
		rev := int64(4)
		row := append(doc, bson.E{Key: "mcp_revision", Value: rev})
		mt.AddMockResponses(cursor("user_tokens", row), count(1), write(1), write(0), write(1), write(1))
		change := MCPClientChange{ID: token.Hex(), Revision: &rev, MCPOrgIDs: []string{otherOrg}}
		resp, err := UpdateMCPScope(ctx, s, user, change)
		require.NoError(mt, err)
		require.Equal(mt, 409, resp.Code)
		events := mt.GetAllStartedEvents()
		require.Equal(mt, "organization", events[2].Command.Lookup("update").StringValue())
		require.Equal(mt, "user_tokens", events[3].Command.Lookup("update").StringValue())
		require.Equal(mt, "organization", events[4].Command.Lookup("update").StringValue())
		update := events[3].Command.Lookup("updates", "0").Document()
		require.Equal(mt, rev, update.Lookup("q", "mcp_revision").AsInt64())
		require.Equal(mt, change.MCPOrgIDs[0], update.Lookup("u", "$set", "mcp_org_ids", "0").StringValue())
		assertClientAudit(mt, "client.scope", "denied", owner)
	})
	mt.Run("superadmin can disable but never enable another owner's client", func(mt *mtest.T) {
		s := testClientStore(mt)
		other := &model.User{Id: primitive.NewObjectID(), Role: "superadmin", Status: "enable"}
		otherCtx := context.WithValue(ctx, middleware.UserIdKey, other.Id.Hex())
		change := MCPClientChange{ID: token.Hex(), Revision: &zero, Status: "enable"}
		mt.AddMockResponses(cursor("user_tokens", doc), write(1))
		r, _ := SetMCPStatus(otherCtx, s, other, change)
		require.Equal(mt, 403, r.Code)
		assertClientAudit(mt, "client.enable", "denied", other.Id)
		change.Status = "disable"
		mt.AddMockResponses(cursor("user_tokens", doc), write(1), write(1))
		r, _ = SetMCPStatus(otherCtx, s, other, change)
		require.Zero(mt, r.Code)
		assertClientAudit(mt, "client.disable", "success", other.Id)
	})
	mt.Run("expired or unavailable grants stay disabled", func(mt *mtest.T) {
		s := testClientStore(mt)
		change := MCPClientChange{ID: token.Hex(), Revision: &zero, Status: "enable"}
		row := append(doc, bson.E{Key: "expires_at", Value: time.Unix(10, 0)})
		mt.AddMockResponses(cursor("user_tokens", row), write(1))
		r, _ := SetMCPStatus(ctx, s, user, change)
		require.Equal(mt, 400, r.Code)
		assertClientAudit(mt, "client.enable", "denied", owner)
		mt.AddMockResponses(cursor("user_tokens", doc), count(0), write(1))
		r, _ = SetMCPStatus(ctx, s, user, change)
		require.Equal(mt, 400, r.Code)
		assertClientAudit(mt, "client.enable", "denied", owner)
	})
	mt.Run("PAT cannot issue or reactivate and mixed scopes are rejected", func(mt *mtest.T) {
		s := testClientStore(mt)
		req := &types.UserTokenCreateReq{Name: "client", Scopes: []string{model.MCPScope}, MCPOrgIDs: []string{org.Hex()}}
		mt.AddMockResponses(write(1))
		created, _ := NewUserProfileLogic(pat, s).UserTokenCreate(req)
		require.Equal(mt, 403, created.Code)
		assertClientAudit(mt, "client.create", "denied", owner)
		req.Scopes = append(req.Scopes, "*")
		mt.AddMockResponses(write(1))
		created, _ = NewUserProfileLogic(ctx, s).UserTokenCreate(req)
		require.Equal(mt, 400, created.Code)
		assertClientAudit(mt, "client.create", "denied", owner)
		mt.AddMockResponses(cursor("user_tokens", doc), write(1))
		r, _ := NewUserProfileLogic(pat, s).UserTokenSetStatus(&types.UserTokenSetStatusReq{Id: token.Hex(), Status: "enable"})
		require.Equal(mt, 403, r.Code)
		assertClientAudit(mt, "client.enable", "denied", owner)
	})
	mt.Run("profile hides delegated grants from PAT and disabled accounts", func(mt *mtest.T) {
		s := testClientStore(mt)
		ordinary := bson.D{{Key: "_id", Value: primitive.NewObjectID()}, {Key: "scopes", Value: bson.A{"*"}}}
		mt.AddMockResponses(cursor("user_tokens", doc, ordinary))
		r, _ := NewUserProfileLogic(pat, s).UserTokenList()
		require.Zero(mt, r.Code)
		require.Len(mt, r.List, 1)
		require.Equal(mt, []string{"*"}, r.List[0].Scopes)
		inactive := bson.D{{Key: "_id", Value: owner}, {Key: "status", Value: "disable"}, {Key: "role", Value: "superadmin"}}
		mt.AddMockResponses(cursor("user_tokens", doc), cursor("user", inactive))
		r, _ = NewUserProfileLogic(ctx, s).UserTokenList()
		require.Empty(mt, r.List)
		mt.AddMockResponses(cursor("user", inactive), write(1))
		req := &types.UserTokenCreateReq{Name: "client", Scopes: []string{model.MCPScope}, MCPOrgIDs: []string{org.Hex()}}
		created, _ := NewUserProfileLogic(ctx, s).UserTokenCreate(req)
		require.Equal(mt, 403, created.Code)
		assertClientAudit(mt, "client.create", "denied", owner)
	})
	mt.Run("stale or missing revisions never write", func(mt *mtest.T) {
		s := testClientStore(mt)
		change := MCPClientChange{ID: token.Hex(), Status: "disable"}
		mt.AddMockResponses(write(1))
		r, _ := SetMCPStatus(ctx, s, user, change)
		require.Equal(mt, 400, r.Code)
		change.Revision = &zero
		row := append(doc, bson.E{Key: "mcp_revision", Value: int64(1)})
		mt.AddMockResponses(cursor("user_tokens", row), write(1))
		r, _ = SetMCPStatus(ctx, s, user, change)
		require.Equal(mt, 409, r.Code)
		assertClientAudit(mt, "client.disable", "denied", owner)
		for _, command := range mt.GetAllStartedEvents() {
			require.NotEqual(mt, "update", command.CommandName)
		}
	})
	mt.Run("profile honors restricted MCP menus and leaves ordinary PATs available", func(mt *mtest.T) {
		s := testClientStore(mt)
		profile := NewUserProfileLogic(ctx, s)
		restricted := menu("/another-menu")
		mt.AddMockResponses(cursor("user", acct), restricted, write(1))
		req := &types.UserTokenCreateReq{Name: "client", Scopes: []string{model.MCPScope}, MCPOrgIDs: []string{org.Hex()}}
		created, err := profile.UserTokenCreate(req)
		require.NoError(mt, err)
		require.Equal(mt, 403, created.Code)
		assertClientAudit(mt, "client.create", "denied", owner)

		ordinary := bson.D{{Key: "_id", Value: primitive.NewObjectID()}, {Key: "scopes", Value: bson.A{"*"}}}
		mt.AddMockResponses(cursor("user_tokens", doc, ordinary), cursor("user", acct), restricted)
		result, err := profile.UserTokenList()
		require.NoError(mt, err)
		require.Zero(mt, result.Code)
		require.Len(mt, result.List, 1)
		require.Equal(mt, []string{"*"}, result.List[0].Scopes)

		for _, status := range []string{model.StatusEnable, model.StatusDisable} {
			mt.AddMockResponses(cursor("user_tokens", doc), cursor("user", acct), restricted, write(1))
			res, err := profile.UserTokenSetStatus(&types.UserTokenSetStatusReq{Id: token.Hex(), Status: status})
			require.NoError(mt, err)
			require.Equal(mt, 403, res.Code)
			assertClientAudit(mt, "client."+status, "denied", owner)
		}
		for _, event := range mt.GetAllStartedEvents() {
			require.NotEqual(mt, "update", event.CommandName)
			if event.CommandName == "insert" {
				require.Equal(mt, "mcp_audit", event.Command.Lookup("insert").StringValue())
			}
		}
		mt.AddMockResponses(cursor("user_tokens"), write(1))
		created, err = profile.UserTokenCreate(&types.UserTokenCreateReq{Name: "ordinary", Scopes: []string{"*"}})
		require.NoError(mt, err)
		require.Zero(mt, created.Code)
		mt.AddMockResponses(cursor("user_tokens", ordinary), write(1))
		changed, err := profile.UserTokenSetStatus(&types.UserTokenSetStatusReq{Id: result.List[0].Id, Status: model.StatusDisable})
		require.NoError(mt, err)
		require.Zero(mt, changed.Code)
	})
	mt.Run("profile checks the current role and respects superadmin and legacy menus", func(mt *mtest.T) {
		s := testClientStore(mt)
		super := bson.D{{Key: "_id", Value: owner}, {Key: "role", Value: model.RoleSuperadmin}, {Key: "status", Value: model.StatusEnable}}
		custom := bson.D{{Key: "_id", Value: owner}, {Key: "role", Value: "custom"}, {Key: "status", Value: model.StatusEnable}}
		superCtx := context.WithValue(ctx, middleware.RoleKey, model.RoleSuperadmin)
		for _, tc := range []struct {
			ctx       context.Context
			responses []bson.D
			visible   int
		}{
			{superCtx, []bson.D{cursor("user", super)}, 1},
			{ctx, []bson.D{cursor("user", super)}, 0},
			{context.WithValue(ctx, middleware.RoleKey, "custom"), []bson.D{cursor("user", custom)}, 0},
			{ctx, []bson.D{cursor("user", acct), menu()}, 0},
			{ctx, []bson.D{cursor("user", acct), menu("/settings-mcp")}, 1},
			{ctx, []bson.D{cursor("user", acct), cursor("role")}, 0},
		} {
			mt.AddMockResponses(cursor("user_tokens", doc))
			mt.AddMockResponses(tc.responses...)
			res, err := NewUserProfileLogic(tc.ctx, s).UserTokenList()
			require.NoError(mt, err)
			require.Zero(mt, res.Code)
			require.Len(mt, res.List, tc.visible)
		}
	})
	mt.Run("issuance audits token ID only", func(mt *mtest.T) {
		s := testClientStore(mt)
		mt.AddMockResponses(cursor("user", acct), menu("/settings-mcp"), count(1), cursor("mcp_config"),
			cursor("user_tokens"), write(1), write(1), write(1), write(1))
		req := &types.UserTokenCreateReq{Name: "client", Scopes: []string{model.MCPScope}, MCPOrgIDs: []string{org.Hex()}}
		created, _ := NewUserProfileLogic(ctx, s).UserTokenCreate(req)
		require.Zero(mt, created.Code)
		require.NotEmpty(mt, created.Token)
		assertClientAudit(mt, "client.create", "success", owner)
		events := mt.GetAllStartedEvents()
		require.Equal(mt, created.Id, events[len(events)-1].Command.Lookup("documents", "0", "token_id").StringValue())
	})
}
