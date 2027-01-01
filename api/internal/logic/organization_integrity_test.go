package logic

import (
	"context"
	"fmt"
	"math"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/logic/common"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestOrganizationMutations(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	s.OrganizationModel = model.NewOrganizationModel(s.MongoDB)
	current := func(id string) (string, string) {
		t.Helper()
		if _, err := primitive.ObjectIDFromHex(id); err != nil {
			return "", ""
		}
		org, err := s.OrganizationModel.FindById(ctx, id)
		require.NoError(t, err)
		if org == nil {
			return "", ""
		}
		return org.EditRevision(), org.Name
	}
	save := func(body string) int {
		t.Helper()
		r := httptest.NewRequest("POST", "/organization/save", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		var req types.OrganizationSaveReq
		require.NoError(t, httpx.Parse(r, &req))
		req.Revision, _ = current(req.Id)
		res, err := NewOrganizationSaveLogic(ctx, s).OrganizationSave(&req)
		require.NoError(t, err)
		return res.Code
	}
	status := func(id, value string) int {
		t.Helper()
		revision, _ := current(id)
		res, err := NewOrganizationUpdateStatusLogic(ctx, s).OrganizationUpdateStatus(&types.OrganizationUpdateStatusReq{Id: id, Status: value, Revision: revision})
		require.NoError(t, err)
		return res.Code
	}
	remove := func(id string) int {
		t.Helper()
		revision, name := current(id)
		res, err := NewOrganizationDeleteLogic(ctx, s).OrganizationDelete(&types.OrganizationDeleteReq{Id: id, Revision: revision, ConfirmName: name})
		require.NoError(t, err)
		return res.Code
	}
	require.Zero(t, save(`{"name":" 甲 ","description":"保留","status":"disable"}`))
	list, err := NewOrganizationListLogic(ctx, s).OrganizationList(&types.PageReq{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Len(t, list.List, 1)
	org := list.List[0]
	readName := func() string {
		t.Helper()
		names, err := common.LoadOrgMap(ctx, s, org.Id)
		require.NoError(t, err)
		return names[org.Id]
	}
	require.Equal(t, "disable", org.Status)
	require.Equal(t, "甲", readName())
	require.Zero(t, save(fmt.Sprintf(`{"id":%q,"name":"乙","description":"保留"}`, org.Id)))
	require.Equal(t, "乙", readName())
	got, err := s.OrganizationModel.FindById(ctx, org.Id)
	require.NoError(t, err)
	require.Equal(t, "保留", got.Description)
	require.Equal(t, "disable", got.Status)
	require.Zero(t, save(fmt.Sprintf(`{"id":%q,"name":"乙","description":""}`, org.Id)))
	require.Equal(t, 400, save(`{"name":"丙","status":"unknown"}`))
	require.Equal(t, 400, save(fmt.Sprintf(`{"id":%q,"name":"丙","status":"unknown"}`, org.Id)))
	require.Equal(t, 400, status(org.Id, "invalid"))
	require.Zero(t, status(org.Id, "enable"))
	require.Zero(t, status(org.Id, "enable"))
	got, err = s.OrganizationModel.FindById(ctx, org.Id)
	require.NoError(t, err)
	require.Empty(t, got.Description)
	require.Equal(t, "enable", got.Status)
	require.Equal(t, "乙", got.Name)
	require.Zero(t, remove(org.Id))
	require.Empty(t, readName())
	for id, code := range map[string]int{"invalid": 400, org.Id: 404} {
		require.Equal(t, code, save(fmt.Sprintf(`{"id":%q,"name":"乙"}`, id)))
		require.Equal(t, code, status(id, "enable"))
		require.Equal(t, code, remove(id))
	}
}

func TestOrganizationPagesAndCache(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	s.OrganizationModel = model.NewOrganizationModel(s.MongoDB)
	now := time.Now()
	var rows []any
	for i := 0; i < 105; i++ {
		rows = append(rows, model.Organization{Id: primitive.NewObjectID(), Name: fmt.Sprint(i), CreateTime: now})
	}
	_, err := s.MongoDB.Collection("organization").InsertMany(ctx, rows)
	require.NoError(t, err)
	list := func(page, size int) []types.Organization {
		t.Helper()
		result, err := NewOrganizationListLogic(ctx, s).OrganizationList(&types.PageReq{Page: page, PageSize: size})
		require.NoError(t, err)
		require.Zero(t, result.Code)
		require.Equal(t, 105, result.Total)
		return result.List
	}
	require.Len(t, list(1, 20), 20)
	first := list(1, 200)
	require.Len(t, first, 100)
	require.Equal(t, "104", first[0].Name)
	require.Equal(t, "5", first[99].Name)
	last := list(2, 100)
	require.Len(t, last, 5)
	require.Equal(t, "4", last[0].Name)
	require.Empty(t, list(math.MaxInt, 100))
	var ids []string
	for _, org := range append(first, last...) {
		ids = append(ids, org.Id)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	names, err := common.LoadOrgMap(cancelled, s, ids...)
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, names)
	names, err = common.LoadOrgMap(ctx, s, ids...)
	require.NoError(t, err)
	require.Len(t, names, 105)
}
