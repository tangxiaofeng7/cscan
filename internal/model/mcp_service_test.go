package model

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestGrantOrganizationsLimits(t *testing.T) {
	raw := make([]string, MaxGrantOrgs)
	for i := range raw {
		raw[i] = primitive.NewObjectID().Hex()
	}
	ids, err := GrantOrganizations(raw)
	require.NoError(t, err)
	require.Len(t, ids, 100)
	for i, id := range ids {
		require.Equal(t, raw[i], id.Hex())
	}
	for _, input := range [][]string{
		nil, {}, {"*"}, {primitive.NilObjectID.Hex()}, {raw[0], raw[0]}, {" " + raw[0]},
		{"1234567890ABCDEF12345678"}, append(slices.Clone(raw), primitive.NewObjectID().Hex()),
	} {
		_, err := GrantOrganizations(input)
		require.Error(t, err)
	}
}

func TestMCPServiceReleaseAndRollback(t *testing.T) {
	id, owner := primitive.NewObjectID(), primitive.NewObjectID()
	doc := MCPService{ID: id, OwnerID: owner}
	spec := MCPServiceSpec{Name: "Service", OrgIDs: []string{owner.Hex(), id.Hex()}, AllowedTools: []string{"list_projects"}}
	now := time.Unix(1720000000, 0)
	run := func(action string, spec *MCPServiceSpec, version int64) {
		t.Helper()
		next, err := doc.Next(action, spec, version, owner.Hex(), now)
		require.NoError(t, err)
		require.Equal(t, doc.Revision+1, next.Revision)
		require.Equal(t, id, next.ID)
		require.Equal(t, owner, next.OwnerID)
		doc = next
	}
	run("save", &spec, 0)
	require.False(t, doc.Active())
	run("publish", nil, 0)
	require.True(t, doc.Active())
	require.Nil(t, doc.Draft)
	first := doc.Live
	run("pause", nil, 0)
	changed := MCPServiceSpec{Name: "Restricted", OrgIDs: []string{id.Hex()}, AllowedTools: []string{"get_task"}}
	run("save", &changed, 0)
	require.Equal(t, first, doc.Live)
	run("publish", nil, 0)
	require.False(t, doc.Enabled)
	require.Equal(t, *first, doc.History[0])
	require.Equal(t, changed, doc.Live.MCPServiceSpec)
	run("save", &changed, 0)
	run("rollback", nil, 1)
	require.False(t, doc.Enabled)
	require.Equal(t, changed, *doc.Draft)
	require.EqualValues(t, 3, doc.Live.Version)
	require.Equal(t, spec, doc.Live.MCPServiceSpec)
	run("resume", nil, 0)
	require.True(t, doc.Active())
	for range 12 {
		run("save", &changed, 0)
		run("publish", nil, 0)
	}
	require.Len(t, doc.History, 10)
	for i, old := range doc.History {
		require.Equal(t, doc.Live.Version-int64(i+1), old.Version)
	}
	for _, invalid := range []struct {
		action  string
		spec    *MCPServiceSpec
		version int64
	}{
		{"rollback", nil, 1}, {"rollback", nil, 0}, {"rollback", &spec, 12},
		{"resume", nil, 0}, {"pause", &spec, 0}, {"save", nil, 0},
		{"publish", nil, 0}, {"publish", nil, 3}, {"delete", nil, 0},
	} {
		_, err := doc.Next(invalid.action, invalid.spec, invalid.version, owner.Hex(), now)
		require.ErrorIs(t, err, ErrMCPInvalid)
	}
	doc.Revision = math.MaxInt64
	_, err := doc.Next("save", &spec, 0, owner.Hex(), now)
	require.ErrorIs(t, err, ErrMCPInvalid)
}

func TestMCPServiceOnlyNarrowsGrants(t *testing.T) {
	owner, orgA, orgB := primitive.NewObjectID(), primitive.NewObjectID().Hex(), primitive.NewObjectID().Hex()
	spec := MCPServiceSpec{Name: "Summary", OrgIDs: []string{orgB}, AllowedTools: []string{"list_tasks", "list_projects"}}
	doc := MCPService{ID: primitive.NewObjectID(), OwnerID: owner, Revision: 2, Enabled: true,
		Live: &MCPRelease{MCPServiceSpec: spec, Version: 1}}
	global := MCPConfig{Enabled: true, AllowedTools: []string{"get_project", "list_projects"}}
	client := []string{orgA, orgB}
	ids, cfg := doc.Intersect(client, global)
	require.Equal(t, []string{orgB}, ids)
	require.Equal(t, []string{"list_projects"}, cfg.AllowedTools)
	require.Equal(t, []string{orgA, orgB}, client)
	require.Equal(t, []string{"get_project", "list_projects"}, global.AllowedTools)
	ids, _ = doc.Intersect(client[:1], global)
	require.Empty(t, ids)
	ids, cfg = doc.Intersect(client, MCPConfig{})
	require.Empty(t, ids)
	require.False(t, cfg.Enabled)
	doc.Enabled = false
	ids, cfg = doc.Intersect(client, global)
	require.Empty(t, ids)
	require.False(t, cfg.Enabled)
	for _, tools := range [][]string{nil, {}, {"list_tasks", "list_tasks"}, {"get_asset_detail"},
		{"unlisted"}, {"get_inventory_quality"}, {"list_tasks", "get_platform_health"}} {
		spec.AllowedTools = tools
		require.False(t, spec.Valid())
	}
	spec.AllowedTools = []string{"list_assets", "get_asset_detail"}
	require.True(t, spec.Valid())
	for _, name := range []string{"", " test", "two\nlines", PATPrefix + "test", strings.Repeat("界", 54)} {
		spec.Name = name
		require.False(t, spec.Valid())
	}
}
