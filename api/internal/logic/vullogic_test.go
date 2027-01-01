package logic

import (
	"context"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestVulListPreservesFiltersAndLegacyRows(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	rows := []model.Vul{
		{Host: "one.test", Tags: []string{"Audit"}, Severity: "high"},
		{Host: "two.test", Status: model.VulStatusOpen},
		{Host: "three.test", Tags: []string{"audit"}, Status: model.VulStatusFixed},
		{Host: "four.test", Tags: []string{"audit"}, IsRisk: true},
		{Host: "other.invalid", Tags: []string{"audit"}},
	}
	m := s.GetVulModel()
	for i := range rows {
		require.NoError(t, m.Insert(ctx, &rows[i]))
	}
	risk := false
	for _, sort := range []string{"", "severity"} {
		resp, err := NewVulListLogic(ctx, s).VulList(&types.VulListReq{
			Query: ".test", IsRisk: &risk, Status: model.VulStatusOpen, KeywordAny: []string{"audit"}, Sort: sort,
		})
		require.NoError(t, err)
		require.Zero(t, resp.Code)
		require.Equal(t, 1, resp.Total)
		require.Len(t, resp.List, 1)
		require.Equal(t, rows[0].Id.Hex(), resp.List[0].Id)
		require.Equal(t, model.VulStatusOpen, resp.List[0].Status)
	}
	detail := NewVulDetailLogic(ctx, s)
	req := &types.VulDetailReq{Id: rows[0].Id.Hex()}
	resp, err := detail.VulDetail(req)
	require.NoError(t, err)
	require.Equal(t, model.VulStatusOpen, resp.Data.Status)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	resp, err = NewVulDetailLogic(cancelled, s).VulDetail(req)
	require.NoError(t, err)
	require.Equal(t, 503, resp.Code)
	for id, code := range map[string]int{"invalid": 400, primitive.NewObjectID().Hex(): 404} {
		resp, err = detail.VulDetail(&types.VulDetailReq{Id: id})
		require.NoError(t, err)
		require.Equal(t, code, resp.Code)
	}
}

func TestVulReverifyFiltersAndCounts(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	m := s.GetVulModel()
	rows := []model.Vul{
		{VulName: "legacy"},
		{VulName: "manual", Status: "fixed"},
		{VulName: "clear", Status: "fixed", ReverifyStatus: "done", ReverifyConclusion: "fixed"},
		{VulName: "waiting", Status: "fixed", ReverifyStatus: "reverifying"},
		{VulName: "offline", Status: "fixed", ReverifyStatus: "failed", ReverifyConclusion: "unreachable"},
		{VulName: "untested", Status: "fixed", ReverifyStatus: "done", ReverifyConclusion: "reachable_untested"},
		{VulName: "pending", Status: "fixed", ReverifyStatus: "done", ReverifyConclusion: "fixed", VerifyPending: true},
		{VulName: "unknown", Status: "open", ReverifyStatus: "failed", ReverifyConclusion: "inconclusive", VerifyPending: true},
		{VulName: "found-1", Status: "open", ReverifyStatus: "done", ReverifyConclusion: "still_vuln", Severity: "high"},
		{VulName: "found-2", Status: "open", ReverifyStatus: "done", ReverifyConclusion: "still_vuln", Severity: "low"},
	}
	for i := range rows {
		require.NoError(t, m.Insert(ctx, &rows[i]))
	}
	list := NewVulListLogic(ctx, s)
	stats := NewVulStatLogic(ctx, s)
	check := func(req types.VulListReq, open, fixed, marked int, names ...string) {
		t.Helper()
		req.Sort, req.PageSize = "severity", 2
		var got []string
		for offset := 0; offset < max(1, len(names)); offset += req.PageSize {
			req.Page = offset/req.PageSize + 1
			resp, err := list.VulList(&req)
			require.NoError(t, err)
			require.Zero(t, resp.Code)
			require.Equal(t, len(names), resp.Total)
			require.Len(t, resp.List, min(req.PageSize, len(names)-offset))
			for _, row := range resp.List {
				got = append(got, row.VulName)
			}
		}
		require.ElementsMatch(t, names, got)
		counts, err := stats.VulStat(&req)
		require.NoError(t, err)
		require.Zero(t, counts.Code)
		require.Equal(t, []int{len(names), open, fixed, marked}, []int{counts.Total, counts.Open, counts.Fixed, counts.MarkedFixed})
	}
	check(types.VulListReq{}, 4, 2, 4, "legacy", "manual", "clear", "waiting", "offline", "untested", "pending", "unknown", "found-1", "found-2")
	check(types.VulListReq{Status: "fixed"}, 0, 2, 0, "manual", "clear")
	check(types.VulListReq{Status: "marked_fixed"}, 0, 0, 4, "waiting", "offline", "untested", "pending")
	check(types.VulListReq{ReverifyStatus: "idle"}, 1, 1, 0, "legacy", "manual")
	check(types.VulListReq{ReverifyStatus: "reverifying"}, 0, 0, 1, "waiting")
	check(types.VulListReq{ReverifyStatus: "fixed"}, 0, 1, 0, "clear")
	check(types.VulListReq{ReverifyStatus: "unreachable"}, 0, 0, 1, "offline")
	check(types.VulListReq{ReverifyStatus: "reachable_untested"}, 0, 0, 1, "untested")
	check(types.VulListReq{ReverifyStatus: "inconclusive"}, 1, 0, 1, "unknown", "pending")
	check(types.VulListReq{VerifyPending: true}, 1, 0, 3, "offline", "untested", "pending", "unknown")
	check(types.VulListReq{VerifyPending: true, ReverifyStatus: "unreachable"}, 0, 0, 1, "offline")
	check(types.VulListReq{VerifyPending: true, ReverifyStatus: "fixed"}, 0, 0, 0)
	check(types.VulListReq{Status: "marked_fixed", ReverifyStatus: "inconclusive"}, 0, 0, 1, "pending")
	check(types.VulListReq{Status: "open", ReverifyStatus: "still_vuln", Severity: "high", Query: "found"}, 1, 0, 0, "found-1")
	check(types.VulListReq{Status: "open", ReverifyStatus: "still_vuln", Severity: "high", Query: "found-2"}, 0, 0, 0)
	check(types.VulListReq{Status: "fixed", ReverifyStatus: "still_vuln"}, 0, 0, 0)
}

func TestVulListRejectsUnknownReverifyFilter(t *testing.T) {
	_, err := vulListFilter(&types.VulListReq{ReverifyStatus: "unsupported"})
	require.Error(t, err)
}

func TestVulMutationsRefreshStats(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	m := s.GetVulModel()
	var ids []string
	for _, host := range []string{"a.test", "b.test", "c.test"} {
		row := &model.Vul{Host: host}
		require.NoError(t, m.Insert(ctx, row))
		ids = append(ids, row.Id.Hex())
	}
	check := func(total int) {
		t.Helper()
		stats, err := NewVulStatLogic(ctx, s).VulStat(&types.VulListReq{})
		require.NoError(t, err)
		require.Zero(t, stats.Code)
		require.Equal(t, total, stats.Total)
	}
	l := NewVulLogic(ctx, s)
	check(3)
	invalid := []string{ids[0], "invalid"}
	bad, err := l.VulBatchDelete(&types.VulBatchDeleteReq{Ids: invalid})
	require.NoError(t, err)
	require.Equal(t, 400, bad.Code)
	update, err := NewVulUpdateStatusLogic(ctx, s).VulUpdateStatus(&types.VulUpdateStatusReq{Ids: invalid, Status: model.VulStatusFixed})
	require.NoError(t, err)
	require.Equal(t, 400, update.Code)
	row, err := m.FindById(ctx, ids[0])
	require.NoError(t, err)
	require.NotNil(t, row)
	require.Empty(t, row.Status)
	resp, err := l.VulDelete(&types.VulDeleteReq{Id: ids[0]})
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	check(2)
	resp, err = l.VulBatchDelete(&types.VulBatchDeleteReq{Ids: ids[1:2]})
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	check(1)
	resp, err = l.VulBatchDelete(&types.VulBatchDeleteReq{Ids: ids[2:]})
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	check(0)
}
