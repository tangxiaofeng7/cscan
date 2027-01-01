package logic

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
)

func TestBusinessAppNamesAreLocalToOrganization(t *testing.T) {
	for range 2 {
		names, err := normalizeBusinessApps([]string{"  Portal　Ａ  ", "财务   系统"})
		require.NoError(t, err)
		require.Equal(t, []string{"Portal A", "财务 系统"}, names)
	}
	_, err := normalizeBusinessApps([]string{strings.Repeat("账", 64)})
	require.NoError(t, err)
	for _, names := range [][]string{
		{"Portal A", "portal　Ａ"}, {"  "}, {"portal\nA"}, {"portal.invalid"},
		{"192.0.2.1"}, {"2001:db8::1"}, {"<script>"}, {strings.Repeat("账", 65)}, make([]string, 101),
	} {
		_, err := normalizeBusinessApps(names)
		require.Error(t, err)
	}
}

func TestBusinessAppOmissionPreservesRegistry(t *testing.T) {
	for _, tc := range []struct {
		body string
		want []string
	}{
		{`{"name":"Org"}`, nil},
		{`{"name":"Org","businessApps":[]}`, []string{}},
		{`{"name":"Org","businessApps":["App"]}`, []string{"App"}},
	} {
		r := httptest.NewRequest("POST", "/api/v1/organization/save", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		var req types.OrganizationSaveReq
		require.NoError(t, httpx.Parse(r, &req))
		got, err := normalizeBusinessApps(req.BusinessApps)
		require.NoError(t, err)
		require.Equal(t, tc.want, got)
	}
}

func TestBusinessAppsArePrivate(t *testing.T) {
	for _, value := range []any{model.Organization{BusinessApps: []string{"Confidential"}}, types.Organization{}} {
		data, err := json.Marshal(value)
		require.NoError(t, err)
		require.NotContains(t, string(data), "businessApps")
		require.NotContains(t, string(data), "Confidential")
	}
	base := context.WithValue(t.Context(), middleware.UserIdKey, "user")
	pat := context.WithValue(base, middleware.TokenIdKey, "token")
	for _, ctx := range []context.Context{
		context.WithValue(base, middleware.RoleKey, model.RoleUser),
		context.WithValue(base, middleware.RoleKey, "custom"),
		context.WithValue(pat, middleware.RoleKey, model.RoleSuperadmin),
	} {
		l := NewOrganizationSaveLogic(ctx, &svc.ServiceContext{})
		resp, err := l.OrganizationSave(&types.OrganizationSaveReq{Name: "Org", BusinessApps: []string{}})
		require.NoError(t, err)
		require.Equal(t, 403, resp.Code)
	}
}

func TestImportOwnershipIsOptionalAndRequiresAnAdminSession(t *testing.T) {
	base := context.WithValue(t.Context(), middleware.UserIdKey, "user")
	admin := context.WithValue(base, middleware.RoleKey, model.RoleSuperadmin)
	for _, ctx := range []context.Context{
		t.Context(), context.WithValue(base, middleware.RoleKey, model.RoleUser),
		context.WithValue(admin, middleware.TokenIdKey, "token"),
	} {
		l := NewAssetImportLogic(ctx, &svc.ServiceContext{})
		require.Nil(t, l.importOwnership(&types.AssetImportReq{}))
		for _, req := range []*types.AssetImportReq{
			{OrgId: "org"}, {TaskId: "task"}, {BusinessApp: "app"},
		} {
			require.Equal(t, 403, l.importOwnership(req).Code)
		}
	}
}
