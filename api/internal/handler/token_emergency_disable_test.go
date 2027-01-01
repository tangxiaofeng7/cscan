package handler

import (
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestTokenEmergencyDisableMongo(t *testing.T) {
	a := newManagementAPI(t)
	owner, session := a.account(t, "revocation-owner", model.RoleSuperadmin)
	_, other := a.account(t, "revocation-peer", model.RoleUser)
	tokens := a.s.UserTokenModel.Collection()
	audits := a.s.MongoDB.Collection("mcp_audit")

	for _, kind := range []string{"api", "mcp", "legacy"} {
		for _, damaged := range []string{"last_used_ip", "last_used_at"} {
			t.Run(kind+"/"+damaged, func(t *testing.T) {
				ctx := t.Context()
				id := primitive.NewObjectID()
				orgs := []string{primitive.NewObjectID().Hex()}
				doc := bson.M{
					"_id": id, "user_id": owner.Id, "session_version": owner.SessionVersion,
					"name": "fixture channel", "status": model.StatusEnable, "token_hash": "fixture-" + id.Hex(),
					"last_used_ip": "198.51.100.17", "last_used_at": time.Unix(100, 0),
				}
				// The malformed value must neither block revocation nor be copied into the audit.
				doc[damaged] = bson.M{"unexpected": "private-usage-marker"}
				path := "user/token/setStatus"
				change := bson.M{"id": id.Hex(), "status": model.StatusDisable}
				var revision int64
				if kind == "api" {
					change["kind"] = "api"
					doc["scopes"] = []string{"organization:read"}
					doc["api_grant"] = model.APIGrant{OrgIDs: orgs, Routes: []string{"POST /api/v1/organization/list"}}
				} else {
					doc["scopes"] = []string{model.MCPScope}
					doc["mcp_org_ids"], doc["mcp_grant_frozen"] = orgs, true
					tools := []string{"list_projects"}
					if kind == "legacy" {
						// A missing mcp_revision on a pre-upgrade record denotes revision zero.
						path = "mcp/client/status"
						doc["prefix"] = model.PATPrefix
						doc["mcp_grant"] = model.LegacyMCPGrant(model.MCPConfig{AllowedTools: tools}, nil, orgs)
					} else {
						change["kind"] = "mcp"
						revision = 4
						doc["mcp_revision"], doc["prefix"] = revision, model.MCPKeyPrefix
						doc["mcp_grant"] = model.MCPGrant{Version: model.MCPGrantVersion, Tools: tools}
					}
				}
				_, err := tokens.InsertOne(ctx, doc)
				require.NoError(t, err)
				// A typed UserToken read would itself fail on the legacy field.
				read := func() bson.Raw {
					t.Helper()
					row, err := tokens.FindOne(ctx, bson.M{"_id": id}).Raw()
					require.NoError(t, err)
					return row
				}
				before := read()
				if kind == "api" {
					a.post(t, other, path, change, 404, nil)
				} else {
					change["revision"] = revision + 1
					a.post(t, session, path, change, 409, nil)
					change["revision"] = revision
				}
				require.Equal(t, before, read(), "a refused request changed the token")
				a.post(t, session, path, change, 0, nil)
				after := read()
				require.Equal(t, model.StatusDisable, after.Lookup("status").StringValue())
				for _, key := range []string{"last_used_ip", "last_used_at", "user_id", "session_version", "scopes",
					"api_grant", "mcp_grant", "mcp_org_ids", "token_hash"} {
					require.Equal(t, before.Lookup(key), after.Lookup(key), key)
				}
				filter := bson.M{"token_id": id.Hex(), "action": "client.disable", "outcome": "success"}
				n, err := audits.CountDocuments(ctx, filter)
				require.NoError(t, err)
				if kind == "api" {
					require.Zero(t, n)
					require.Zero(t, after.Lookup("mcp_revision").Type)
					return
				}
				require.Equal(t, revision+1, after.Lookup("mcp_revision").AsInt64())
				require.EqualValues(t, 1, n)
				event, err := audits.FindOne(ctx, filter).Raw()
				require.NoError(t, err)
				require.Equal(t, owner.Id.Hex(), event.Lookup("actor_id").StringValue())
				require.Equal(t, doc["name"], event.Lookup("client_name").StringValue())
				require.Equal(t, orgs[0], event.Lookup("org_ids", "0").StringValue())
				require.Equal(t, "192.0.2.1", event.Lookup("ip").StringValue()) // httptest peer
				require.NotContains(t, event.String(), "private-usage-marker")
				require.NotContains(t, event.String(), doc["token_hash"])
			})
		}
	}
}
