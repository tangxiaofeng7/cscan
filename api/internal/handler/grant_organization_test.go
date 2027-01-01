package handler

import (
	"testing"

	"cscan/api/internal/logic"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// An independent deletion can read zero references immediately before an
// authorization write commits. Its old snapshot must not delete the parent.
func TestGrantOrganizationDeletionMongo(t *testing.T) {
	for _, scenario := range []string{"personal", "legacy", "scope", "draft", "rollback"} {
		t.Run(scenario, func(t *testing.T) {
			s, ctx, owner, ids := grantFixture(t)
			reader := model.NewOrganizationModel(s.MongoDB)
			target := ids[1]
			var change logic.MCPClientChange
			if scenario == "scope" {
				doc := &model.UserToken{
					UserId: owner.Id, TokenHash: primitive.NewObjectID().Hex(), Scopes: []string{model.MCPScope},
					MCPOrgIDs: ids[:1], MCPGrant: model.LegacyMCPGrant(model.MCPConfig{
						AllowedTools: []string{"list_projects"},
					}, nil, ids[:2]),
				}
				require.NoError(t, s.UserTokenModel.Insert(ctx, doc))
				change = logic.MCPClientChange{ID: doc.Id.Hex(), Revision: new(int64), MCPOrgIDs: ids[:2]}
			}
			var serviceID string
			var revision int64
			service := func(operation string, orgs []string, version int64) {
				t.Helper()
				req := logic.MCPServiceChange{ID: serviceID, Revision: &revision, Operation: operation, Version: version}
				if orgs != nil {
					req.Draft = &model.MCPServiceSpec{Name: "Summary", OrgIDs: orgs, AllowedTools: []string{"list_projects"}}
				}
				result, err := logic.ChangeMCPService(ctx, s, owner, req)
				require.NoError(t, err)
				require.Zero(t, result.Code)
				require.NotNil(t, result.Service)
				serviceID, revision = result.Service.ID.Hex(), result.Service.Revision
			}
			if scenario == "rollback" {
				service("save", ids[:2], 0)
				service("publish", nil, 0)
				service("save", ids[:1], 0)
				service("publish", nil, 0)
			}
			snapshot, err := reader.FindById(ctx, target)
			require.NoError(t, err)
			require.NotNil(t, snapshot)
			counts, err := reader.ReferenceCounts(ctx, snapshot)
			require.NoError(t, err)
			for key, n := range counts {
				require.Zero(t, n, key)
			}

			switch scenario {
			case "personal", "legacy":
				req := types.UserTokenCreateReq{Name: "Summary", ExpiresType: "permanent"}
				if scenario == "personal" {
					req.Kind, req.ResourceMode, req.OrgIDs = "api", "organizations", ids[:2]
					req.Scopes = []string{"organization:read"}
				} else {
					req.Scopes, req.MCPOrgIDs = []string{model.MCPScope}, ids[:2]
				}
				resp, err := logic.NewUserProfileLogic(ctx, s).UserTokenCreate(&req)
				require.NoError(t, err)
				require.Zero(t, resp.Code)
			case "scope":
				resp, err := logic.UpdateMCPScope(ctx, s, owner, change)
				require.NoError(t, err)
				require.Zero(t, resp.Code)
			case "draft":
				service("save", ids[:2], 0)
			case "rollback":
				service("rollback", nil, 1)
			}
			counts, err = reader.ReferenceCounts(ctx, snapshot)
			require.NoError(t, err)
			require.EqualValues(t, 1, counts["tokens"]+counts["services"])
			deleted, err := reader.DeleteUnusedVersion(ctx, snapshot)
			require.NoError(t, err)
			require.False(t, deleted, "stale zero-reference check deleted an organization in use")
			current, err := reader.FindById(ctx, target)
			require.NoError(t, err)
			require.NotNil(t, current)
			require.Equal(t, snapshot.EditRevision(), current.EditRevision())
			n, err := s.MongoDB.Collection("organization").CountDocuments(ctx, bson.M{"pending_grants.0": bson.M{"$exists": true}})
			require.NoError(t, err)
			require.Zero(t, n)
		})
	}
}
