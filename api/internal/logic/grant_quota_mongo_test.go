package logic

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestReactivationGrantConflictMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	owner, org := primitive.NewObjectID(), primitive.NewObjectID()
	ctx = context.WithValue(ctx, middleware.UserIdKey, owner.Hex())
	_, err := db.Collection("organization").InsertOne(ctx, bson.M{"_id": org, "status": model.StatusEnable})
	require.NoError(t, err)
	tokens := model.NewUserTokenModel(db)
	grant := &model.APIGrant{OrgIDs: []string{org.Hex()}, Routes: []string{"POST /api/v1/organization/list"}}
	for _, tc := range []struct {
		name   string
		before *model.APIGrant
		change bson.M
	}{
		{"grant removed", grant, bson.M{"api_grant": nil}},
		{"grant added", nil, bson.M{"api_grant": grant}},
		{"organizations changed", grant, bson.M{"api_grant.org_ids": []string{primitive.NewObjectID().Hex()}}},
		{"routes changed", grant, bson.M{"api_grant.routes": []string{}}},
		{"scopes changed", grant, bson.M{"scopes": []string{"user:read"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := primitive.NewObjectID()
			_, err := tokens.Collection().InsertOne(ctx, model.UserToken{
				Id: id, UserId: owner, TokenHash: id.Hex(), Status: model.StatusDisable,
				Scopes: []string{"organization:read"}, APIGrant: tc.before,
			})
			require.NoError(t, err)
			// Change the authorization after lookup, immediately before
			// the conditional update reaches MongoDB on the second client.
			var changed atomic.Bool
			monitor := &event.CommandMonitor{Started: func(_ context.Context, event *event.CommandStartedEvent) {
				if event.CommandName != "update" || !changed.CompareAndSwap(false, true) {
					return
				}
				result, err := tokens.Collection().UpdateByID(ctx, id, bson.M{"$set": tc.change})
				require.NoError(t, err)
				require.EqualValues(t, 1, result.ModifiedCount)
			}}
			client, err := mongo.Connect(ctx, options.Client().SetDirect(true).SetMonitor(monitor).
				SetHosts([]string{"127.0.0.1:" + testdb.Port(t)}).SetServerSelectionTimeout(3*time.Second))
			require.NoError(t, err)
			defer func() { require.NoError(t, client.Disconnect(ctx)) }()
			s := &svc.ServiceContext{MongoDB: db, UserTokenModel: model.NewUserTokenModel(client.Database(db.Name()))}
			resp, err := NewUserProfileLogic(ctx, s).UserTokenSetStatus(&types.UserTokenSetStatusReq{
				Id: id.Hex(), Kind: "api", Status: model.StatusEnable,
			})
			require.NoError(t, err)
			require.True(t, changed.Load())
			require.Equal(t, 409, resp.Code)
			doc, err := tokens.FindByIdAndUserId(ctx, id, owner)
			require.NoError(t, err)
			require.NotNil(t, doc)
			require.Equal(t, model.StatusDisable, doc.Status)
			require.Zero(t, doc.QuotaSlot)
		})
	}
}

func TestGrantQuotaMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	owner := &model.User{Id: primitive.NewObjectID(), Role: model.RoleSuperadmin, Status: model.StatusEnable}
	org := primitive.NewObjectID()
	_, err := db.Collection(model.UserCollection).InsertOne(ctx, owner)
	require.NoError(t, err)
	_, err = db.Collection("organization").InsertOne(ctx, bson.M{"_id": org, "status": model.StatusEnable})
	require.NoError(t, err)
	ctx = context.WithValue(ctx, middleware.UserIdKey, owner.Id.Hex())
	ctx = context.WithValue(ctx, middleware.RoleKey, owner.Role)
	tokens := model.NewUserTokenModel(db)
	insert := func(status, scope string) *model.UserToken {
		t.Helper()
		doc := &model.UserToken{UserId: owner.Id, TokenHash: primitive.NewObjectID().Hex(), Status: status,
			Scopes: []string{scope}}
		if scope == model.MCPScope {
			doc.MCPOrgIDs = []string{org.Hex()}
		}
		// Existing installations have active records without quota slots.
		doc.Id = primitive.NewObjectID()
		_, err := tokens.Collection().InsertOne(ctx, doc)
		require.NoError(t, err)
		return doc
	}
	mcp := insert(model.StatusDisable, model.MCPScope)
	pat := insert(model.StatusDisable, "user:read")
	for i := 0; i < model.MaxTokensPerUser-1; i++ {
		insert(model.StatusEnable, "user:read")
	}
	// Preserve the pre-slot fixture while running the same migration as startup.
	require.NoError(t, model.FreezeLegacyMCPGrants(ctx, db))
	base := &svc.ServiceContext{MongoDB: db, UserTokenModel: tokens, UserModel: model.NewUserModel(db), OrganizationModel: model.NewOrganizationModel(db)}
	t.Run("concurrent issuance", func(t *testing.T) {
		// Hold all first writes until the readers have observed the same free
		// slot. A count followed by an unconstrained insert always loses here.
		const writers = 5
		var arrivals atomic.Int32
		done := make(chan struct{})
		monitor := &event.CommandMonitor{Started: func(ctx context.Context, e *event.CommandStartedEvent) {
			if e.CommandName != "insert" || e.Command.Lookup("insert").StringValue() != "user_tokens" {
				return
			}
			if arrivals.Add(1) == writers {
				close(done)
			}
			select {
			case <-done:
			case <-ctx.Done():
			case <-time.After(3 * time.Second):
			}
		}}
		client, err := mongo.Connect(ctx, options.Client().SetDirect(true).SetMonitor(monitor).
			SetHosts([]string{"127.0.0.1:" + testdb.Port(t)}).SetServerSelectionTimeout(3*time.Second))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, client.Disconnect(ctx)) })
		monitored := &svc.ServiceContext{MongoDB: db, UserModel: base.UserModel, OrganizationModel: base.OrganizationModel,
			UserTokenModel: model.NewUserTokenModel(client.Database(db.Name()))}
		results := make(chan int, writers)
		for i := 0; i < writers; i++ {
			go func() {
				req := &types.UserTokenCreateReq{Name: "client", Scopes: []string{model.MCPScope}, MCPOrgIDs: []string{org.Hex()}}
				if i%2 == 1 {
					req.Scopes = []string{"user:read"}
					req.MCPOrgIDs = nil
				}
				res, err := NewUserProfileLogic(ctx, monitored).UserTokenCreate(req)
				if err != nil || res == nil {
					results <- -1
					return
				}
				results <- res.Code
			}()
		}
		counts := map[int]int{}
		for i := 0; i < writers; i++ {
			counts[<-results]++
		}
		t.Cleanup(func() {
			_, err := tokens.Collection().DeleteMany(ctx, bson.M{"name": "client"})
			require.NoError(t, err)
		})
		require.Equal(t, map[int]int{0: 1, 400: writers - 1}, counts)
		count, err := tokens.CountByUserId(ctx, owner.Id, 0)
		require.NoError(t, err)
		require.EqualValues(t, model.MaxTokensPerUser, count)
	})
	t.Run("reactivation", func(t *testing.T) {
		profile := NewUserProfileLogic(ctx, base)
		created, err := profile.UserTokenCreate(&types.UserTokenCreateReq{Name: "last", Scopes: []string{"user:read"}})
		require.NoError(t, err)
		require.Zero(t, created.Code)
		zero := int64(0)
		change := MCPClientChange{ID: mcp.Id.Hex(), Revision: &zero, Status: model.StatusEnable}
		res, err := SetMCPStatus(ctx, base, owner, change)
		require.NoError(t, err)
		require.Equal(t, 400, res.Code)
		require.Contains(t, res.Msg, "10")
		for _, doc := range []*model.UserToken{mcp, pat} {
			res, err := profile.UserTokenSetStatus(&types.UserTokenSetStatusReq{Id: doc.Id.Hex(), Status: model.StatusEnable})
			require.NoError(t, err)
			require.Equal(t, 400, res.Code)
			saved, err := tokens.FindByIdAndUserId(ctx, doc.Id, owner.Id)
			require.NoError(t, err)
			require.NotNil(t, saved)
			require.Equal(t, model.StatusDisable, saved.Status)
		}
		// Expiration must free a slot even though no status update occurred.
		_, err = tokens.Collection().UpdateOne(ctx, bson.M{"user_id": owner.Id, "status": model.StatusEnable, "name": "last"},
			bson.M{"$set": bson.M{"expires_at": time.Now().Add(-time.Minute)}})
		require.NoError(t, err)
		res, err = SetMCPStatus(ctx, base, owner, change)
		require.NoError(t, err)
		require.Zero(t, res.Code)
		changed, err := profile.UserTokenSetStatus(&types.UserTokenSetStatusReq{Id: mcp.Id.Hex(), Status: model.StatusDisable})
		require.NoError(t, err)
		require.Zero(t, changed.Code)
		changed, err = profile.UserTokenSetStatus(&types.UserTokenSetStatusReq{Id: pat.Id.Hex(), Status: model.StatusEnable})
		require.NoError(t, err)
		require.Zero(t, changed.Code)
		count, err := tokens.CountByUserId(ctx, owner.Id, 0)
		require.NoError(t, err)
		require.EqualValues(t, model.MaxTokensPerUser, count)
	})
}
