package handler

import (
	"net/http"
	"testing"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestDashboardSessionReadMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: "dash-view", MenuPaths: []string{"/dashboard"}}))
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: "no-dash", MenuPaths: []string{"/report"}}))
	_, admin := a.account(t, "dash-admin", model.RoleSuperadmin)
	_, reader := a.account(t, "dash-reader", "dash-view")
	_, other := a.account(t, "dash-other", "no-dash")
	now := time.Now()
	_, err := a.s.MongoDB.Collection("asset").InsertMany(ctx, []any{
		bson.M{"category": "domain", "create_time": now},
		bson.M{"category": "ip", "first_seen_time": now.AddDate(0, 0, -10)},
	})
	require.NoError(t, err)
	_, err = a.s.MongoDB.Collection("asset_target_meta").InsertMany(ctx, []any{
		bson.M{"_id": "domain:fixture.invalid"}, bson.M{"_id": "domain:archived.invalid", "archived": true},
	})
	require.NoError(t, err)

	const privateName = "dashboard-private-node"
	require.NoError(t, a.s.RedisClient.SAdd(ctx, "cscan:workers", privateName).Err())
	beat := `{"workerName":"` + privateName + `","sampledAt":"` + now.UTC().Format(time.RFC3339) + `","cpuLoad":18}`
	require.NoError(t, a.s.RedisClient.Set(ctx, "cscan:worker:"+privateName, beat, 0).Err())
	var summary types.DashboardSummaryResp
	a.post(t, reader, "dashboard/summary", struct{}{}, 0, &summary)
	require.Empty(t, summary.Unavailable)
	require.Equal(t, 2, summary.AssetTotal)
	require.Equal(t, 1, summary.Groups)
	require.Equal(t, 1, summary.WorkerOnline)
	require.False(t, summary.Evaluated)
	require.NotNil(t, summary.AssetChanges)
	require.EqualValues(t, 1, summary.AssetChanges.NewInWindow)

	var changes types.DashboardChangesResp
	a.post(t, reader, "dashboard/changes", types.DashboardChangesReq{Days: 7}, 0, &changes)
	require.NotNil(t, changes.Asset)
	require.EqualValues(t, 2, changes.Asset.Total)
	require.Equal(t, map[string]int64{"domain": 1}, changes.Asset.ByCategory)
	require.Equal(t, 50.0, changes.Asset.GrowthRate)
	require.NotNil(t, changes.Risk)
	require.Zero(t, changes.Risk.Open)

	read := func(token string) logic.DashboardResourceData {
		t.Helper()
		var result struct{ Data logic.DashboardResourceData }
		a.post(t, token, "dashboard/resources", struct{}{}, 0, &result)
		require.True(t, result.Data.Host.Online)
		require.False(t, result.Data.WorkersUnavailable)
		require.Len(t, result.Data.Workers, 1)
		require.True(t, result.Data.Workers[0].Online)
		require.Equal(t, new(18.0), result.Data.Workers[0].Resources.CPUPercent)
		return result.Data
	}
	// Prime both caches as a viewer. An administrator still gets the real
	// fixture name, but the same account's dashboard-only token must not.
	view := read(reader)
	require.Empty(t, view.Host.Name)
	require.Regexp(t, "^Worker [0-9A-F]{8}$", view.Workers[0].Name)
	require.Equal(t, privateName, read(admin).Workers[0].Name)
	grant := types.UserTokenCreateReq{
		Kind: "api", Name: "dashboard only", Scopes: []string{"dashboard:read"},
		ResourceMode: "account", ExpiresType: "permanent",
	}
	var preview logic.TokenPreview
	a.post(t, admin, "user/token/preview", grant, 0, &preview)
	grant.ReviewedRoutes = preview.Routes
	var limited types.UserTokenCreateResp
	a.post(t, admin, "user/token/issue", grant, 0, &limited)
	require.NotEmpty(t, limited.Token)
	require.Equal(t, view, read(limited.Token))
	require.Equal(t, privateName, read(admin).Workers[0].Name)
	for _, route := range []string{"summary", "changes", "resources"} {
		a.check(t, other, http.MethodPost, "/api/v1/dashboard/"+route, struct{}{}, 403, 403, nil)
	}
}
