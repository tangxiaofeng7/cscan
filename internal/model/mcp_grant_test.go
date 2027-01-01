package model

import (
	"slices"
	"testing"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestMCPGrantBoundary(t *testing.T) {
	org := primitive.NewObjectID().Hex()
	g := &MCPGrant{Version: MCPGrantVersion, Tools: []string{"list_projects"}, Revision: 0}
	require.True(t, g.Valid())
	for _, tools := range [][]string{nil, {}, {"*"}, {"get_asset_detail"}, {"list_tasks", "list_tasks"}} {
		bad := *g
		bad.Tools = tools
		require.False(t, bad.Valid())
	}
	token := &UserToken{MCPOrgIDs: []string{org}, Scopes: []string{MCPScope}, MCPGrant: g}
	require.True(t, token.AcceptsMCPKey(MCPKeyPrefix))
	require.False(t, token.AcceptsMCPKey(PATPrefix))
	token.MCPServiceID = primitive.NewObjectID().Hex()
	require.False(t, token.AcceptsMCPKey(MCPKeyPrefix))
	token.MCPGrant = nil
	require.False(t, token.AcceptsMCPKey(MCPKeyPrefix))
	require.False(t, token.AcceptsMCPKey(PATPrefix))
	token.MCPGrant = LegacyMCPGrant(MCPConfig{AllowedTools: LegacyMCPTools()}, nil, []string{org})
	require.True(t, token.AcceptsMCPKey(PATPrefix))
	require.False(t, token.AcceptsMCPKey(MCPKeyPrefix))
	secret, err := GenerateMCPKey()
	require.NoError(t, err)
	require.Len(t, secret, len(MCPKeyPrefix)+43)
	require.True(t, ContainsCredential(secret))
	require.False(t, ContainsCredential("ARTEX"))
}

func TestMCPPlatformDelegation(t *testing.T) {
	for _, group := range MCPToolGroups() {
		for _, name := range group.Tools {
			if name == "get_asset_detail" {
				continue // requires list_assets
			}
			g := &MCPGrant{Version: MCPGrantVersion, Tools: []string{name}, Platform: group.Platform}
			require.True(t, g.Valid(), name)
			g.Platform = !g.Platform
			require.False(t, g.Valid(), name)
		}
	}
	old := &MCPGrant{Version: LegacyMCPVersion, LegacyOrgIDs: []string{primitive.NewObjectID().Hex()}, Tools: []string{"get_inventory_quality"}}
	require.False(t, old.Valid())
	old.Platform, old.Tools = true, []string{"get_policy_status"}
	require.False(t, old.Valid())
}

func TestFreezeLegacyMCPGrantsMongo(t *testing.T) {
	db := testdb.Open(t)
	ctx := t.Context()
	id1, id2, serviceID := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
	org, other := primitive.NewObjectID().Hex(), primitive.NewObjectID().Hex()
	tokens := db.Collection("user_tokens")
	for _, id := range []primitive.ObjectID{id1, id2} {
		row := bson.M{"_id": id, "scopes": []string{MCPScope}, "mcp_org_ids": []string{org, other}}
		if id == id2 {
			row["mcp_service_id"] = serviceID.Hex()
		}
		_, err := tokens.InsertOne(ctx, row)
		require.NoError(t, err)
	}
	_, err := db.Collection(MCPServices).InsertOne(ctx, bson.M{
		"_id": serviceID, "owner_id": primitive.NewObjectID(), "enabled": false, "revision": 2,
		"live": bson.M{"name": "paused", "version": 1, "org_ids": []string{org}, "allowed_tools": []string{"list_tasks"}},
	})
	require.NoError(t, err)
	cfg, err := SaveMCPConfig(ctx, db, MCPConfig{Enabled: true, AllowedTools: []string{"list_projects", "list_tasks"}}, "owner")
	require.NoError(t, err)
	require.NoError(t, FreezeLegacyMCPGrants(ctx, db))
	cfg.AllowedTools = MCPTools()
	_, err = SaveMCPConfig(ctx, db, cfg, "owner")
	require.NoError(t, err)
	require.NoError(t, FreezeLegacyMCPGrants(ctx, db))
	var doc UserToken
	require.NoError(t, tokens.FindOne(ctx, bson.M{"_id": id1}).Decode(&doc))
	require.Equal(t, []string{"list_projects", "list_tasks"}, doc.MCPGrant.Tools)
	require.True(t, doc.AcceptsMCPKey(PATPrefix))
	require.NoError(t, tokens.FindOne(ctx, bson.M{"_id": id2}).Decode(&doc))
	require.Equal(t, []string{"list_tasks"}, doc.MCPGrant.Tools)
	require.True(t, slices.Equal([]string{org}, doc.MCPGrant.LegacyOrgIDs))
	require.Equal(t, serviceID.Hex(), doc.MCPServiceID)
}
