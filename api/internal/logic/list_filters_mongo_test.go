package logic

import (
	"fmt"
	"math"
	"testing"
	"time"

	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestOpenListPageBounds(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	for _, collection := range []string{"asset", "vul", "cert"} {
		for i := 0; i < 3; i++ {
			_, err := s.MongoDB.Collection(collection).InsertOne(ctx, bson.M{"host": fmt.Sprintf("row-%d.invalid", i)})
			require.NoError(t, err)
		}
	}
	lists := map[string]func(types.OpenPageReq) (*types.OpenListData, error){
		"assets": func(p types.OpenPageReq) (*types.OpenListData, error) {
			r, err := NewOpenAssetsLogic(ctx, s).Assets(&types.OpenAssetsReq{OpenPageReq: p})
			if err != nil {
				return nil, err
			}
			return r.Data, nil
		},
		"vulns": func(p types.OpenPageReq) (*types.OpenListData, error) {
			r, err := NewOpenVulnsLogic(ctx, s).Vulns(&types.OpenVulnsReq{OpenPageReq: p})
			if err != nil {
				return nil, err
			}
			return r.Data, nil
		},
		"certs": func(p types.OpenPageReq) (*types.OpenListData, error) {
			r, err := NewOpenCertsLogic(ctx, s).Certs(&types.OpenCertsReq{OpenPageReq: p})
			if err != nil {
				return nil, err
			}
			return r.Data, nil
		},
	}
	for name, list := range lists {
		for _, tc := range []struct {
			label                       string
			page, size, wantSize, count int
		}{
			{"default", 0, 0, 20, 3},
			{"limit", 1, 101, 100, 3},
			{"last", 2, 2, 2, 1},
			{"past", 3, 2, 2, 0},
			{"wrapped", math.MaxInt/2 + 2, 4, 4, 0},
			{"maximum", math.MaxInt, 100, 100, 0},
		} {
			t.Run(name+"/"+tc.label, func(t *testing.T) {
				data, err := list(types.OpenPageReq{Page: tc.page, PageSize: tc.size})
				require.NoError(t, err)
				require.NotNil(t, data)
				require.EqualValues(t, 3, data.Total)
				require.Equal(t, max(tc.page, 1), data.Page)
				require.Equal(t, tc.wantSize, data.PageSize)
				require.NotNil(t, data.Items)
				require.Len(t, data.Items, tc.count)
			})
		}
	}
}

func TestCertificateListPageDefaults(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	logic := NewCertLogic(ctx, s)
	now := time.Now().Add(24 * time.Hour)
	for i := 0; i < 11; i++ {
		_, err := s.MongoDB.Collection("cert").InsertOne(ctx, bson.M{
			"host": fmt.Sprintf("page-%d.invalid", i), "not_after": now,
		})
		require.NoError(t, err)
	}
	seen := make(map[string]bool)
	for page, expected := range []int{10, 1, 0} {
		res, err := logic.GetCertList(&types.CertListReq{Page: []int{0, 2, 3}[page], Validity: "valid"})
		require.NoError(t, err)
		require.EqualValues(t, 11, res.Total)
		require.Len(t, res.List, expected)
		for _, row := range res.List {
			require.False(t, seen[row.Id])
			seen[row.Id] = true
		}
	}
	require.Len(t, seen, 11)
}

func TestCertificateMissingAndValidityWindow(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	certs := NewCertLogic(ctx, s)
	open := NewOpenCertDetailLogic(ctx, s)
	for _, tc := range []struct {
		id   string
		code int
		msg  string
	}{
		{"invalid", xerr.ParamError, "证书 id 无效"},
		{primitive.NewObjectID().Hex(), xerr.CertNotFound, "证书不存在"},
	} {
		result, err := certs.GetCertDetail(&types.CertDetailReq{Id: tc.id})
		require.NoError(t, err)
		require.Equal(t, tc.code, result.Code)
		_, err = open.CertDetail(&types.OpenCertDetailReq{Id: tc.id})
		var business *xerr.CodeError
		require.ErrorAs(t, err, &business)
		require.Equal(t, tc.code, business.Code)
		require.Equal(t, tc.msg, business.Msg)
	}

	now := time.Now().Truncate(time.Second)
	for i := -1; i <= 6; i++ {
		_, err := s.MongoDB.Collection("cert").InsertOne(ctx, bson.M{
			"host": fmt.Sprintf("host-%d.invalid", i), "not_after": now.Add(time.Duration(i) * time.Hour),
		})
		require.NoError(t, err)
	}
	for _, tc := range []struct{ hours, expected int }{{-1, 6}, {4, 3}, {6, 1}, {7, 0}} {
		result, err := certs.GetCertList(&types.CertListReq{
			Validity: "valid", ExpiredAfter: fmt.Sprint(now.Add(time.Duration(tc.hours) * time.Hour).Unix()),
			ExpiredBefore: fmt.Sprint(now.Add(6 * time.Hour).Unix()), Page: 1, PageSize: 20,
		})
		require.NoError(t, err)
		require.EqualValues(t, tc.expected, result.Total)
		require.Len(t, result.List, tc.expected)
	}
}

func TestCategoryOrgFilterAndInvalidation(t *testing.T) {
	ctx := t.Context()
	s := newTestSvcCtxDB(t)
	s.OrganizationModel = model.NewOrganizationModel(s.MongoDB)
	alpha, beta := primitive.NewObjectID(), primitive.NewObjectID()
	_, err := s.MongoDB.Collection("organization").InsertMany(ctx, []any{
		bson.M{"_id": alpha, "name": "Alpha"}, bson.M{"_id": beta, "name": "Beta"},
	})
	require.NoError(t, err)
	_, err = s.MongoDB.Collection("asset").InsertMany(ctx, []any{
		bson.M{"host": "alpha.invalid", "org_id": alpha.Hex(), "app": []string{"One", "Shared"}, "icon_hash": "a", "icon_hash_bytes": []byte{1}},
		bson.M{"host": "beta.invalid", "org_id": beta.Hex(), "app": []string{"Two", "Shared"}, "icon_hash": "b", "icon_hash_bytes": []byte{2}},
	})
	require.NoError(t, err)
	apps, icons := NewAppListLogic(ctx, s), NewIconListLogic(ctx, s)
	check := func(org, query string, count int) {
		t.Helper()
		res, err := apps.AppList(&types.AppListReq{OrgId: org, Query: query, Page: 1, PageSize: 20})
		require.NoError(t, err)
		require.EqualValues(t, count, res.Total)
		require.Len(t, res.List, count)
		if org == beta.Hex() {
			for _, item := range res.List {
				require.Equal(t, []string{"beta.invalid"}, item.Assets)
				require.Equal(t, "Beta", item.OrgName)
			}
		}
	}
	check("", "", 3)
	check(beta.Hex(), "", 2)
	check(beta.Hex(), "one", 0)
	check(beta.Hex(), "SHARED", 1)
	check("", "", 3)
	before, err := icons.IconStat()
	require.NoError(t, err)
	require.Equal(t, 2, before.Total)
	for _, ids := range [][]string{{"One", "absent"}, {"absent"}} {
		r, err := apps.AppBatchDelete(&types.AppBatchDeleteReq{Ids: ids})
		require.NoError(t, err)
		require.Equal(t, xerr.NotFound, r.Code)
	}
	r, err := apps.AppBatchDelete(&types.AppBatchDeleteReq{Ids: []string{"One", "One"}})
	require.NoError(t, err)
	require.Zero(t, r.Code)
	check("", "", 2)
	after, err := icons.IconStat()
	require.NoError(t, err)
	require.Equal(t, 1, after.Total)
	for _, code := range []int{0, xerr.NotFound} {
		r, err = icons.IconBatchDelete(&types.IconBatchDeleteReq{Ids: []string{"b"}})
		require.NoError(t, err)
		require.Equal(t, code, r.Code)
	}
	check("", "", 0)
	check(beta.Hex(), "", 0)
}

func TestIconStatCountsDistinctIconsAndNewAssets(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	_, err := s.MongoDB.Collection("asset").InsertMany(ctx, []any{
		bson.M{"icon_hash": "shared", "icon_hash_bytes": []byte{1}, "new": true},
		bson.M{"icon_hash": "shared", "icon_hash_bytes": []byte{1}, "new": true},
		bson.M{"icon_hash": "other", "icon_hash_bytes": []byte{2}, "new": true},
		bson.M{"icon_hash": "other", "icon_hash_bytes": []byte{2}, "new": false},
		bson.M{"new": true},
	})
	require.NoError(t, err)

	icons := NewIconListLogic(ctx, s)
	page, err := icons.IconList(&types.IconListReq{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Zero(t, page.Code)
	require.Len(t, page.List, 2)
	stats, err := icons.IconStat()
	require.NoError(t, err)
	require.Zero(t, stats.Code)
	// total 按可展示的图标去重，newCount 统计带图标标识的新增资产条数。
	require.Equal(t, 2, stats.Total)
	require.EqualValues(t, page.Total, stats.Total)
	require.Equal(t, 3, stats.NewCount)
}

func TestChangeListOmittedTaskMatchesOnlyEmptyString(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	// 使用原始文档区分缺少 task_id 和显式存储空字符串的记录。
	emptyID := primitive.NewObjectID()
	_, err := s.MongoDB.Collection("scan_diff").InsertMany(ctx, []any{
		bson.M{"_id": emptyID, "diff_type": "asset", "task_id": ""},
		bson.M{"diff_type": "asset"},
		bson.M{"diff_type": "asset", "task_id": "other"},
	})
	require.NoError(t, err)

	page, err := NewAssetDiffListLogic(ctx, s).AssetDiffList(&types.AssetDiffListReq{})
	require.NoError(t, err)
	require.Zero(t, page.Code)
	require.Equal(t, 1, page.Total)
	require.Len(t, page.List, 1)
	require.Equal(t, emptyID.Hex(), page.List[0].Id)
	require.Empty(t, page.List[0].TaskId)
}

func TestChangeListPageBounds(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	list := NewAssetDiffListLogic(ctx, s)
	now := time.Now()
	rows := make([]model.ScanDiff, 101)
	for i := range rows {
		rows[i] = model.ScanDiff{TaskId: "example", CreateTime: now}
	}
	require.NoError(t, model.NewScanDiffModel(s.MongoDB).BatchInsert(ctx, rows))
	for _, tc := range []struct{ page, size, count int }{
		{0, 0, 20}, {-1, -1, 20}, {1, 101, 100}, {2, 101, 1}, {6, 0, 1}, {7, 0, 0}, {math.MaxInt, 20, 0},
	} {
		page, err := list.AssetDiffList(&types.AssetDiffListReq{TaskId: "example", Page: tc.page, PageSize: tc.size})
		require.NoError(t, err)
		require.Zero(t, page.Code, "page %d, size %d", tc.page, tc.size)
		require.Equal(t, len(rows), page.Total)
		require.Len(t, page.List, tc.count)
		if tc.count == 1 {
			require.Equal(t, rows[0].Id.Hex(), page.List[0].Id)
		}
	}
}

func TestChangeListAndStatTimeRange(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	list, stats := NewAssetDiffListLogic(ctx, s), NewAssetDiffStatLogic(ctx, s)
	base := time.Date(2026, 9, 10, 0, 0, 0, 0, time.UTC)
	at := func(i int) string { return base.Add(time.Duration(i) * time.Hour).Format(time.RFC3339) }
	m := model.NewScanDiffModel(s.MongoDB)
	for i := range 5 {
		require.NoError(t, m.Insert(ctx, &model.ScanDiff{
			TaskId: "example", DiffType: "asset", ChangeType: []string{"added", "updated"}[i%2],
			CreateTime: base.Add(time.Duration(i) * time.Hour),
		}))
	}
	for _, tc := range []struct {
		start, end string
		total      int
	}{
		{at(1), at(3), 3}, {at(3), "", 2}, {"", at(1), 2}, {at(5), "", 0},
		{"2026-09-10T10:00:00+08:00", at(2), 1}, {"", "", 5},
		{at(2), at(1), -1}, {"bad", "", -1}, {"", "bad", -1},
	} {
		req := types.AssetDiffListReq{TaskId: "example", StartTime: tc.start, EndTime: tc.end, Page: 1, PageSize: 2}
		page, err := list.AssetDiffList(&req)
		require.NoError(t, err)
		sum, err := stats.AssetDiffStat(&types.AssetDiffStatReq{StartTime: tc.start, EndTime: tc.end})
		require.NoError(t, err)
		if tc.total < 0 {
			require.Equal(t, xerr.ParamError, page.Code)
			require.Equal(t, xerr.ParamError, sum.Code)
			continue
		}
		require.Zero(t, page.Code)
		require.Zero(t, sum.Code)
		require.Equal(t, tc.total, page.Total)
		require.Len(t, page.List, min(tc.total, 2))
		require.EqualValues(t, tc.total, sum.Total)
	}
	page, err := list.AssetDiffList(&types.AssetDiffListReq{
		TaskId: "example", ChangeType: "updated", StartTime: at(2), Page: 1, PageSize: 10,
	})
	require.NoError(t, err)
	require.Equal(t, 1, page.Total)
	require.Equal(t, at(3), page.List[0].CreateTime)
}
