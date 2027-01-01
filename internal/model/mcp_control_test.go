package model

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestMCPConfigValidation(t *testing.T) {
	tools := MCPTools()
	require.Len(t, tools, 56)
	require.Equal(t, []string{"list_surface_services", "list_surface_directories", "list_surface_js",
		"list_surface_sensitive_info", "list_surface_vulnerabilities"}, tools[9:14])
	require.Len(t, MCPJobTools(), 3)
	require.Len(t, MCPReconTools(), 2)
	require.Equal(t, tools[len(tools)-5:len(tools)-2], MCPJobTools())
	require.Equal(t, tools[len(tools)-2:], MCPReconTools())
	require.Equal(t, tools[len(tools)-5:], MCPPersonalTools())
	for _, name := range MCPPersonalTools() {
		require.True(t, IsPersonalTool(name))
		require.False(t, HasPlatformSummary([]string{name}))
		require.NotContains(t, LegacyMCPTools(), name)
	}
	require.False(t, IsPersonalTool("list_tasks"))
	for _, group := range MCPToolGroups() {
		require.Equal(t, slices.Contains([]string{"jobs", "recon"}, group.ID), group.Personal, group.ID)
	}
	for name, want := range map[string]bool{
		"get_fingerprint_batch_receipt": true, "get_validation_receipt": true,
		"get_external_search_usage": true, MCPBatchResult: false, MCPSearch: false,
	} {
		require.Equal(t, want, retiredTool(name), name)
	}
	for _, name := range MCPPersonalTools() {
		require.False(t, retiredTool(name))
		require.Contains(t, tools, name)
	}
	require.Len(t, LegacyMCPTools(), 9)
	require.Equal(t, LegacyMCPTools(), tools[:9])
	require.False(t, HasPlatformSummary(LegacyMCPTools()))
	require.True(t, HasPlatformSummary(tools))
	require.True(t, validMCPTools([]string{"list_assets", "get_asset_detail"}))
	require.True(t, validMCPTools(MCPPersonalTools()))
	tools[0] = "changed"
	require.NotContains(t, MCPTools(), "changed")
	for _, cfg := range []MCPConfig{
		{}, {AllowedTools: []string{"*"}}, {AllowedTools: []string{"list_tasks", "list_tasks"}},
		{AllowedTools: []string{"get_asset_detail"}},
		{AllowedTools: []string{}, Revision: -1}, {AllowedTools: []string{}, Revision: math.MaxInt64},
	} {
		_, err := SaveMCPConfig(t.Context(), nil, cfg, "admin")
		require.ErrorIs(t, err, ErrMCPInvalid)
	}
}

func TestMCPConfigRevisions(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("an existing allowlist never opts into new tools", func(mt *mtest.T) {
		legacy := []string{"list_projects_data", "list_tasks", "get_project", "get_inventory_summary", "list_assets"}
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.mcp_config", mtest.FirstBatch, bson.D{
			{Key: "revision", Value: 1}, {Key: "enabled", Value: true}, {Key: "allowed_tools", Value: legacy},
		}))
		cfg, err := LoadMCPConfig(mt.Context(), mt.DB)
		require.NoError(mt, err)
		require.Equal(mt, legacy, cfg.AllowedTools)
	})
	mt.Run("retired counters and receipts never grant access to the full results", func(mt *mtest.T) {
		counters := []string{"get_external_search_usage", "get_task_preview_usage", "get_batch_progress_usage",
			"get_batch_result_usage", "get_validation_result_usage", "get_fingerprint_batch_receipt", "get_validation_receipt"}
		for _, keep := range [][]string{{}, {"list_tasks", "get_platform_health"}} {
			previous := append(keep, counters...)
			mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.mcp_config", mtest.FirstBatch, bson.D{
				{Key: "revision", Value: 3}, {Key: "enabled", Value: true}, {Key: "allowed_tools", Value: previous},
			}))
			cfg, err := LoadMCPConfig(mt.Context(), mt.DB)
			require.NoError(mt, err)
			require.Equal(mt, keep, cfg.AllowedTools)
			require.EqualValues(mt, 3, cfg.Revision)
			require.False(mt, validMCPTools(previous))
			require.False(mt, (&MCPGrant{Version: MCPGrantVersion, Tools: previous, Platform: true}).Valid())
		}
	})
	mt.Run("invalid persisted grant fails closed", func(mt *mtest.T) {
		for _, allowed := range [][]string{nil, {"*"}, {"list_tasks", "list_tasks"}} {
			mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.mcp_config", mtest.FirstBatch, bson.D{
				{Key: "revision", Value: 2}, {Key: "enabled", Value: true}, {Key: "allowed_tools", Value: allowed},
			}))
			cfg, err := LoadMCPConfig(mt.Context(), mt.DB)
			require.ErrorIs(mt, err, ErrMCPInvalid)
			require.Zero(mt, cfg)
		}
	})
	mt.Run("defaults and restricted writes", func(mt *mtest.T) {
		ctx := mt.Context()
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.mcp_config", mtest.FirstBatch))
		cfg, err := LoadMCPConfig(ctx, mt.DB)
		require.NoError(mt, err)
		require.Equal(mt, MCPConfig{Enabled: true, AllowedTools: LegacyMCPTools()}, cfg)
		mt.ClearEvents()
		cfg.UpdatedAt, cfg.UpdatedBy, cfg.AllowedTools = 1, "forged", []string{}
		mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}))
		saved, err := SaveMCPConfig(ctx, mt.DB, cfg, "admin")
		require.NoError(mt, err)
		require.Equal(mt, int64(1), saved.Revision)
		require.Equal(mt, "admin", saved.UpdatedBy)
		require.Greater(mt, saved.UpdatedAt, int64(1))
		require.Equal(mt, []string{}, saved.AllowedTools)
		update := mt.GetStartedEvent().Command.Lookup("updates", "0").Document()
		require.Equal(mt, int64(0), update.Lookup("q", "revision").Int64())
		require.True(mt, update.Lookup("upsert").Boolean())
		require.NotContains(mt, update.String(), "forged")

		mt.AddMockResponses(mtest.CreateWriteErrorsResponse(mtest.WriteError{Code: 11000}))
		_, err = SaveMCPConfig(ctx, mt.DB, cfg, "admin")
		require.ErrorIs(mt, err, ErrMCPConflict)
		mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0}))
		_, err = SaveMCPConfig(ctx, mt.DB, saved, "admin")
		require.ErrorIs(mt, err, ErrMCPConflict)
	})
}

func TestMCPAuditSanitization(t *testing.T) {
	secret := PATPrefix + strings.Repeat("x", 43)
	enabled := false
	a := cleanMCPAudit(MCPAudit{
		Action: secret, Outcome: secret, ClientName: secret, IP: secret, ActorId: secret, TokenId: secret, ServiceID: secret, Version: 9,
		OrgIDs: []string{secret}, Enabled: &enabled, AllowedTools: []string{secret},
	})
	require.Equal(t, MCPAudit{Action: "unknown", Outcome: "error", OrgIDs: []string{}}, a)
	require.Empty(t, cleanMCPAudit(MCPAudit{Action: "client.disable", Reason: secret}).Reason)
	require.Empty(t, cleanMCPAudit(MCPAudit{Action: "auth", Reason: "password.change"}).Reason)
	actor := primitive.NewObjectID().Hex()
	config := MCPAudit{ActorId: actor, Action: "config", Outcome: "success", IP: "127.0.0.1",
		OrgIDs: []string{}, Enabled: &enabled, AllowedTools: []string{"list_tasks"}}
	require.Equal(t, config, cleanMCPAudit(config))
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("TTL date and pagination", func(mt *mtest.T) {
		for range 4 {
			mt.AddMockResponses(mtest.CreateSuccessResponse())
		}
		require.NoError(mt, EnsureMCPIndexes(mt.Context(), mt.DB))
		indexes := mt.GetStartedEvent().Command.Lookup("indexes")
		require.EqualValues(mt, 90*86400, indexes.Array().Lookup("0", "expireAfterSeconds").Int32())
		require.EqualValues(mt, -1, indexes.Array().Lookup("1", "key", "at").Int32())
		require.EqualValues(mt, -1, indexes.Array().Lookup("1", "key", "_id").Int32())
		require.EqualValues(mt, 1, indexes.Array().Lookup("2", "key", "service_id").Int32())
		serviceIndex := mt.GetStartedEvent().Command
		require.Equal(mt, MCPServices, serviceIndex.Lookup("createIndexes").StringValue())
		require.EqualValues(mt, 1, serviceIndex.Lookup("indexes", "0", "key", "owner_id").Int32())
		clientIndex := mt.GetStartedEvent().Command
		require.Equal(mt, "user_tokens", clientIndex.Lookup("createIndexes").StringValue())
		require.True(mt, clientIndex.Lookup("indexes", "0", "partialFilterExpression", "mcp_service_id", "$exists").Boolean())
		RecordMCPAudit(mt.Context(), mt.DB, config)
		doc := mt.GetStartedEvent().Command.Lookup("documents", "0").Document()
		require.Equal(mt, doc.Lookup("at").Int64(), time.UnixMilli(doc.Lookup("created_at").DateTime()).Unix())
		require.False(mt, doc.Lookup("enabled").Boolean())
	})
}
