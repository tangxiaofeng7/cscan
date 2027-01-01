package handler

import (
	"bytes"
	"context"
	"sync/atomic"
	"testing"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// The second client uses the same disposable database. The original client
// can finish a concurrent administrative change without triggering this hook.
func monitoredGrantStore(t *testing.T, db *mongo.Database, monitor *event.CommandMonitor) *svc.ServiceContext {
	t.Helper()
	client, err := mongo.Connect(t.Context(), options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		require.NoError(t, client.Disconnect(ctx))
	})
	monitored := client.Database(db.Name())
	return &svc.ServiceContext{
		MongoDB: monitored, UserModel: model.NewUserModel(monitored),
		UserTokenModel: model.NewUserTokenModel(monitored), OrganizationModel: model.NewOrganizationModel(monitored),
	}
}

func TestGrantReactivationOrganizationChangeMongo(t *testing.T) {
	for _, operation := range []string{"pat", "mcp", "legacy", "already active", "publish", "resume"} {
		t.Run(operation, func(t *testing.T) {
			s, ctx, owner, ids := grantFixture(t)
			ids = ids[:2]
			org, err := s.OrganizationModel.FindById(ctx, ids[1])
			require.NoError(t, err)
			require.NotNil(t, org)
			target := primitive.NewObjectID()
			collection := s.UserTokenModel.Collection()
			spec := model.MCPServiceSpec{Name: "Summary", OrgIDs: ids, AllowedTools: []string{"list_projects"}}
			service := operation == "publish" || operation == "resume"
			if service {
				collection = s.MongoDB.Collection(model.MCPServices)
				doc := model.MCPService{ID: target, OwnerID: owner.Id, Revision: 1}
				if operation == "publish" {
					doc.Draft = &spec
				} else {
					doc.Live = &model.MCPRelease{MCPServiceSpec: spec, Version: 1}
				}
				_, err = collection.InsertOne(ctx, doc)
			} else {
				doc := model.UserToken{
					Id: target, UserId: owner.Id, TokenHash: target.Hex(), Status: model.StatusDisable,
					Scopes: []string{model.MCPScope}, MCPOrgIDs: ids, MCPGrantFrozen: true,
					MCPGrant: &model.MCPGrant{Version: model.MCPGrantVersion, Tools: spec.AllowedTools},
				}
				switch operation {
				case "pat":
					doc.Scopes = []string{"organization:read"}
					doc.MCPOrgIDs, doc.MCPGrant, doc.MCPGrantFrozen = nil, nil, false
					doc.APIGrant = &model.APIGrant{OrgIDs: ids, Routes: []string{"POST /api/v1/organization/list"}}
				case "legacy", "already active":
					doc.MCPGrant = model.LegacyMCPGrant(model.MCPConfig{AllowedTools: spec.AllowedTools}, nil, ids)
					if operation == "already active" {
						doc.Status, doc.QuotaSlot = model.StatusEnable, 1
					}
				}
				_, err = collection.InsertOne(ctx, doc)
			}
			require.NoError(t, err)
			filter := bson.M{"_id": target}
			before, err := collection.FindOne(ctx, filter).Raw()
			require.NoError(t, err)

			// Disable the second organization after validation and quota lookup,
			// immediately before the first attempted write. Never sleep to race.
			var checked, quotaRead, changed atomic.Bool
			var writes atomic.Int32
			monitored := monitoredGrantStore(t, s.MongoDB, &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
				switch e.CommandName {
				case "find", "aggregate":
					if e.Command.Lookup(e.CommandName).StringValue() == "organization" {
						checked.Store(true)
					}
					if e.Command.Lookup("projection", "quota_slot").Type != 0 {
						quotaRead.Store(true)
					}
				case "update":
					if e.Command.Lookup("update").StringValue() == collection.Name() {
						writes.Add(1)
					}
					if !checked.Load() || !changed.CompareAndSwap(false, true) {
						return
					}
					if !service && operation != "already active" {
						require.True(t, quotaRead.Load(), "reservation must follow quota lookup")
					}
					require.NoError(t, s.OrganizationModel.UpdateVersion(ctx, org, bson.M{"status": model.StatusDisable}))
				}
			}})
			run := func(store *svc.ServiceContext, status string) int {
				t.Helper()
				action, revision := operation, int64(0)
				if status == model.StatusDisable {
					action, revision = "pause", 1
				}
				if service {
					result, err := logic.ChangeMCPService(ctx, store, owner, logic.MCPServiceChange{
						ID: target.Hex(), Operation: action, Revision: new(revision + 1),
					})
					require.NoError(t, err)
					if result.Code == 0 {
						require.NotNil(t, result.Service)
						require.Equal(t, status == model.StatusEnable, result.Service.Enabled)
					}
					return result.Code
				}
				if operation == "legacy" || operation == "already active" {
					result, err := logic.SetMCPStatus(ctx, store, owner, logic.MCPClientChange{
						ID: target.Hex(), Status: status, Revision: &revision,
					})
					require.NoError(t, err)
					return result.Code
				}
				req := types.UserTokenSetStatusReq{Id: target.Hex(), Kind: "api", Status: status}
				if operation == "mcp" {
					req.Kind, req.Revision = "mcp", &revision
				}
				result, err := logic.NewUserProfileLogic(ctx, store).UserTokenSetStatus(&req)
				require.NoError(t, err)
				return result.Code
			}
			code := run(monitored, model.StatusEnable)
			require.True(t, changed.Load())
			assert.Equal(t, 409, code)
			assert.Zero(t, writes.Load(), "target write attempted after organization became unavailable")
			after, err := collection.FindOne(ctx, filter).Raw()
			require.NoError(t, err)
			require.True(t, bytes.Equal(before, after), "target or quota changed despite organization conflict")
			n, err := s.MongoDB.Collection("organization").CountDocuments(ctx, bson.M{"pending_grants.0": bson.M{"$exists": true}})
			require.NoError(t, err)
			require.Zero(t, n, "partial reservation leaked")

			setStatus := func(status string) {
				t.Helper()
				current, err := s.OrganizationModel.FindById(ctx, ids[1])
				require.NoError(t, err)
				require.NotNil(t, current)
				require.NoError(t, s.OrganizationModel.UpdateVersion(ctx, current, bson.M{"status": status}))
			}
			setStatus(model.StatusEnable)
			require.Zero(t, run(s, model.StatusEnable), "the same operation should work after explicit reactivation")
			for _, id := range ids {
				current, err := s.OrganizationModel.FindById(ctx, id)
				require.NoError(t, err)
				require.NotNil(t, current)
				require.False(t, current.GrantRevision.IsZero())
			}

			// Loss of an organization cannot prevent revoking the credential
			// or pausing the service that was just activated.
			setStatus(model.StatusDisable)
			require.Zero(t, run(s, model.StatusDisable))
			count, err := s.UserTokenModel.CountByUserId(ctx, owner.Id, owner.SessionVersion)
			require.NoError(t, err)
			require.Zero(t, count)
		})
	}
}

func TestGrantReactivationQuotaRetryMongo(t *testing.T) {
	s, ctx, owner, ids := grantFixture(t)
	org, err := s.OrganizationModel.FindById(ctx, ids[0])
	require.NoError(t, err)
	require.NotNil(t, org)
	target := primitive.NewObjectID()
	_, err = s.UserTokenModel.Collection().InsertOne(ctx, model.UserToken{
		Id: target, UserId: owner.Id, TokenHash: target.Hex(), Status: model.StatusDisable,
		Scopes: []string{"organization:read"}, APIGrant: &model.APIGrant{
			OrgIDs: ids[:1], Routes: []string{"POST /api/v1/organization/list"},
		},
	})
	require.NoError(t, err)
	var attempts, lookups atomic.Int32
	monitored := monitoredGrantStore(t, s.MongoDB, &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
		if e.CommandName == "find" && e.Command.Lookup("projection", "quota_slot").Type != 0 && lookups.Add(1) == 2 {
			// The first write lost its slot. Disable before the second attempt.
			require.NoError(t, s.OrganizationModel.UpdateVersion(ctx, org, bson.M{"status": model.StatusDisable}))
		}
		if e.CommandName == "update" && e.Command.Lookup("update").StringValue() == "user_tokens" &&
			e.Command.Lookup("updates", "0", "u", "$set", "quota_slot").Type != 0 && attempts.Add(1) == 1 {
			// An account-only credential wins the same unique slot.
			require.NoError(t, s.UserTokenModel.Insert(ctx, &model.UserToken{
				UserId: owner.Id, TokenHash: primitive.NewObjectID().Hex(), Scopes: []string{"user:read"},
			}))
		}
	}})
	resp, err := logic.NewUserProfileLogic(ctx, monitored).UserTokenSetStatus(&types.UserTokenSetStatusReq{
		Id: target.Hex(), Kind: "api", Status: model.StatusEnable,
	})
	require.NoError(t, err)
	require.Equal(t, 409, resp.Code)
	require.EqualValues(t, 2, lookups.Load())
	require.EqualValues(t, 1, attempts.Load())
	doc, err := s.UserTokenModel.FindByIdAndUserId(ctx, target, owner.Id)
	require.NoError(t, err)
	require.NotNil(t, doc)
	require.Equal(t, model.StatusDisable, doc.Status)
	require.Zero(t, doc.QuotaSlot)
	count, err := s.UserTokenModel.CountByUserId(ctx, owner.Id, owner.SessionVersion)
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	pending, err := s.MongoDB.Collection("organization").CountDocuments(ctx, bson.M{"pending_grants.0": bson.M{"$exists": true}})
	require.NoError(t, err)
	require.Zero(t, pending)
}
