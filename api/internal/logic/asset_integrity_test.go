package logic

import (
	"context"
	"fmt"
	"math"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

func TestAssetViewsDoNotCacheFailedReads(t *testing.T) {
	s := newTestSvcCtxDB(t)
	s.OrganizationModel = model.NewOrganizationModel(s.MongoDB)
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	check := func(ctx context.Context, want int) {
		t.Helper()
		sites, err := NewSiteLogic(ctx, s).SiteList(&types.SiteListReq{})
		require.NoError(t, err)
		domains, err := NewDomainLogic(ctx, s).DomainList(&types.DomainListReq{})
		require.NoError(t, err)
		ips, err := NewIPLogic(ctx, s).IPList(&types.IPListReq{})
		require.NoError(t, err)
		siteStat, err := NewSiteLogic(ctx, s).SiteStat()
		require.NoError(t, err)
		domainStat, err := NewDomainLogic(ctx, s).DomainStat()
		require.NoError(t, err)
		ipStat, err := NewIPLogic(ctx, s).IPStat()
		require.NoError(t, err)
		for name, code := range map[string]int{
			"site_list": sites.Code, "domain_list": domains.Code, "ip_list": ips.Code,
			"site_stat": siteStat.Code, "domain_stat": domainStat.Code, "ip_stat": ipStat.Code,
		} {
			if code != want {
				t.Errorf("%s code %d, want %d", name, code, want)
			}
			if strings.HasSuffix(name, "_stat") && s.QueryCache.Exists(name) != (want == 0) {
				t.Errorf("%s should only cache successful results", name)
			}
		}
		require.NotNil(t, sites.List)
		require.NotNil(t, domains.List)
		require.NotNil(t, ips.List)
	}
	check(cancelled, 500)
	check(t.Context(), 0)
}

func TestAssetViewPagingAndGrouping(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	s.OrganizationModel = model.NewOrganizationModel(s.MongoDB)
	var rows []any
	for i := 1; i <= 12; i++ {
		host := fmt.Sprintf("row%02d.invalid", i)
		rows = append(rows, bson.M{
			"host": host, "category": "domain", "status": "200", "port": 443, "service": "https",
			"ip": bson.M{"ipv4": bson.A{bson.M{"ip": fmt.Sprintf("192.0.2.%d", i), "location": host}}},
		})
	}
	rows = append(rows, bson.M{
		"category": "domain", "authority": "alias.invalid:80", "port": 80, "service": "http",
		"ip": bson.M{"ipv4": bson.A{
			bson.M{"ip": "192.0.2.13", "location": "west"}, bson.M{"ip": "192.0.2.14", "location": "east"},
			bson.M{"ip": "192.0.2.14", "location": "east"}, bson.M{},
		}},
	})
	_, err := s.MongoDB.Collection("asset").InsertMany(ctx, rows)
	require.NoError(t, err)
	t.Run("overflow", func(t *testing.T) {
		// 使用普通 int 直接算偏移会回绕到第 1 页或负数。
		for _, page := range []int{math.MaxInt/2 + 2, math.MaxInt} {
			sites, err := NewSiteLogic(ctx, s).SiteList(&types.SiteListReq{Page: page, PageSize: 4})
			require.NoError(t, err)
			domains, err := NewDomainLogic(ctx, s).DomainList(&types.DomainListReq{Page: page, PageSize: 4})
			require.NoError(t, err)
			ips, err := NewIPLogic(ctx, s).IPList(&types.IPListReq{Page: page, PageSize: 4})
			require.NoError(t, err)
			if sites.Code != 0 || domains.Code != 0 || ips.Code != 0 || sites.Total != 12 || domains.Total != 13 || ips.Total != 14 ||
				len(sites.List)+len(domains.List)+len(ips.List) != 0 {
				t.Errorf("page %d codes %d/%d/%d, sizes %d/%d/%d", page, sites.Code, domains.Code, ips.Code, len(sites.List), len(domains.List), len(ips.List))
			}
		}
	})
	t.Run("sites", func(t *testing.T) {
		v, err := NewSiteLogic(ctx, s).SiteList(&types.SiteListReq{})
		require.NoError(t, err)
		require.Zero(t, v.Code)
		require.Equal(t, 12, v.Total)
		require.Len(t, v.List, defaultListPageSize)
	})
	t.Run("domains", func(t *testing.T) {
		logic := NewDomainLogic(ctx, s)
		v, err := logic.DomainList(&types.DomainListReq{Page: 1, PageSize: 20})
		require.NoError(t, err)
		require.Zero(t, v.Code)
		require.Equal(t, 13, v.Total)
		require.Len(t, v.List, 13)
		require.Equal(t, "alias.invalid", v.List[0].Domain)
		require.ElementsMatch(t, []string{"192.0.2.13", "192.0.2.14"}, v.List[0].IPs)
		stat, err := logic.DomainStat()
		require.NoError(t, err)
		require.Zero(t, stat.Code)
		require.Equal(t, v.Total, stat.Total)
	})
	t.Run("addresses", func(t *testing.T) {
		logic := NewIPLogic(ctx, s)
		v, err := logic.IPList(&types.IPListReq{})
		require.NoError(t, err)
		require.Zero(t, v.Code)
		require.Equal(t, 14, v.Total)
		require.Len(t, v.List, defaultListPageSize)
		seen := make(map[string]string)
		for page := 1; page <= 2; page++ {
			part, err := logic.IPList(&types.IPListReq{Page: page, PageSize: 7})
			require.NoError(t, err)
			require.Zero(t, part.Code)
			for _, item := range part.List {
				seen[item.IP] = item.Location
				if item.IP == "192.0.2.1" {
					require.Equal(t, []string{"row01.invalid"}, item.Domains)
				}
			}
		}
		require.Len(t, seen, 14)
		require.Equal(t, "west", seen["192.0.2.13"])
		require.Equal(t, "east", seen["192.0.2.14"])
		stat, err := logic.IPStat()
		require.NoError(t, err)
		require.Zero(t, stat.Code)
		require.Equal(t, v.Total, stat.Total)
		require.Equal(t, 2, stat.PortCount)
	})
}

func TestGroupedAssetStatisticsUseEarliestObservation(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	now := time.Now()
	past := now.Add(-48 * time.Hour)
	recent := now.Add(-time.Hour)
	addr := func(ip string) bson.M { return bson.M{"ipv4": bson.A{bson.M{"ip": ip}}} }
	_, err := s.MongoDB.Collection("asset").InsertMany(ctx, []any{
		// 同名域名的最新记录没有地址，旧记录已解析且首次出现早于昨天。
		bson.M{"domain": "existing.invalid", "create_time": recent, "update_time": now},
		bson.M{"domain": "existing.invalid", "create_time": recent, "first_seen_time": past, "update_time": past, "ip": addr("192.0.2.1")},
		// 相同 IP 的另一个新记录不能把旧 IP 计为新增。
		bson.M{"domain": "new.invalid", "create_time": recent, "update_time": now, "ip": addr("192.0.2.1")},
		bson.M{"domain": "empty.invalid", "create_time": past, "ip": addr("")},
		bson.M{"host": "192.0.2.2", "create_time": recent},
		bson.M{"category": "domain", "authority": "[2001:db8::1]:443", "create_time": recent},
	})
	require.NoError(t, err)
	domains, err := NewDomainLogic(ctx, s).DomainStat()
	require.NoError(t, err)
	require.Zero(t, domains.Code)
	require.Equal(t, 3, domains.Total)
	if domains.NewCount != 1 || domains.ResolvedCount != 2 {
		t.Errorf("new domains %d, resolved %d", domains.NewCount, domains.ResolvedCount)
	}
	ips, err := NewIPLogic(ctx, s).IPStat()
	require.NoError(t, err)
	require.Zero(t, ips.Code)
	require.Equal(t, 2, ips.Total)
	require.Equal(t, 1, ips.NewCount)
}

func TestAssetLabelNoOpsAndValidation(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	row := &model.Asset{Host: "labels.invalid", Labels: []string{"stable"}}
	m := s.GetAssetModel()
	require.NoError(t, m.Insert(ctx, row))
	id := row.Id.Hex()
	add := NewAssetAddLabelLogic(ctx, s)
	remove := NewAssetRemoveLabelLogic(ctx, s)
	update := NewAssetUpdateLabelsLogic(ctx, s)
	for bad, expected := range map[string]int{"wrong": 400, primitive.NewObjectID().Hex(): 404} {
		res, err := add.AssetAddLabel(&types.AssetAddLabelReq{Id: bad, Label: "a"})
		require.NoError(t, err)
		require.Equal(t, expected, res.Code)
		res, err = remove.AssetRemoveLabel(&types.AssetRemoveLabelReq{Id: bad, Label: "a"})
		require.NoError(t, err)
		require.Equal(t, expected, res.Code)
		res, err = update.AssetUpdateLabels(&types.AssetUpdateLabelsReq{Id: bad, Labels: []string{"a"}})
		require.NoError(t, err)
		require.Equal(t, expected, res.Code)
	}
	res, err := add.AssetAddLabel(&types.AssetAddLabelReq{Id: id, Label: "  "})
	require.NoError(t, err)
	require.Equal(t, 400, res.Code)
	res, err = update.AssetUpdateLabels(&types.AssetUpdateLabelsReq{Id: id, Labels: nil})
	require.NoError(t, err)
	require.Equal(t, 400, res.Code)
	s.QueryCache.Set("asset_stat:parent", 1)
	res, err = add.AssetAddLabel(&types.AssetAddLabelReq{Id: id, Label: "stable"})
	require.NoError(t, err)
	require.Zero(t, res.Code)
	res, err = remove.AssetRemoveLabel(&types.AssetRemoveLabelReq{Id: id, Label: "absent"})
	require.NoError(t, err)
	require.Zero(t, res.Code)
	history, err := s.GetAssetHistoryModel().FindByAssetId(ctx, id, 0)
	require.NoError(t, err)
	require.Empty(t, history)
	require.True(t, s.QueryCache.Exists("asset_stat:parent"))
	res, err = update.AssetUpdateLabels(&types.AssetUpdateLabelsReq{Id: id, Labels: []string{" $a ", "$a", "new"}})
	require.NoError(t, err)
	require.Zero(t, res.Code)
	require.False(t, s.QueryCache.Exists("asset_stat:parent"))
	got, err := m.FindById(ctx, id)
	require.NoError(t, err)
	require.Equal(t, []string{"$a", "new"}, got.Labels)
	res, err = remove.AssetRemoveLabel(&types.AssetRemoveLabelReq{Id: id, Label: " $a "})
	require.NoError(t, err)
	require.Zero(t, res.Code)
	got, err = m.FindById(ctx, id)
	require.NoError(t, err)
	require.Equal(t, []string{"new"}, got.Labels)
	res, err = update.AssetUpdateLabels(&types.AssetUpdateLabelsReq{Id: id, Labels: []string{}})
	require.NoError(t, err)
	require.Zero(t, res.Code)
	got, err = m.FindById(ctx, id)
	require.NoError(t, err)
	require.Empty(t, got.Labels)
	history, err = s.GetAssetHistoryModel().FindByAssetId(ctx, id, 0)
	require.NoError(t, err)
	require.Len(t, history, 3)
}

func TestAssetLabelConcurrentHistory(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	row := &model.Asset{Host: "labels.invalid"}
	require.NoError(t, s.GetAssetModel().Insert(ctx, row))
	id := row.Id.Hex()
	const n = 6
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n * 2 {
		wg.Go(func() {
			<-start
			res, err := NewAssetAddLabelLogic(ctx, s).AssetAddLabel(&types.AssetAddLabelReq{Id: id, Label: fmt.Sprint("tag", i%n)})
			if err != nil || res.Code != 0 {
				t.Errorf("update: %v %v", err, res)
			}
		})
	}
	close(start)
	wg.Wait()
	got, err := s.GetAssetModel().FindById(ctx, id)
	require.NoError(t, err)
	require.Len(t, got.Labels, n)
	history, err := s.GetAssetHistoryModel().FindByAssetId(ctx, id, 0)
	require.NoError(t, err)
	require.Len(t, history, n)
	seen := map[int]bool{}
	for _, h := range history {
		require.False(t, seen[len(h.Labels)])
		seen[len(h.Labels)] = true
		require.Len(t, h.Changes, 1)
	}
}

func TestAssetLabelPartialFailure(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	coll := s.MongoDB.Collection("asset")
	id := primitive.NewObjectID()
	_, err := coll.InsertOne(ctx, bson.M{"_id": id, "labels": []string{"old"}, "title": 123})
	require.NoError(t, err)
	add := NewAssetAddLabelLogic(ctx, s)
	res, err := add.AssetAddLabel(&types.AssetAddLabelReq{Id: id.Hex(), Label: "new"})
	require.NoError(t, err)
	require.Equal(t, 500, res.Code)
	require.NoError(t, coll.FindOne(ctx, bson.M{"_id": id, "labels": []string{"old"}}).Err())
	_, err = coll.UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": bson.M{"title": "valid"}})
	require.NoError(t, err)
	require.NoError(t, s.MongoDB.CreateView(ctx, "asset_history", "other", mongo.Pipeline{}))
	s.QueryCache.Set("asset_stat:parent", 1)
	res, err = add.AssetAddLabel(&types.AssetAddLabelReq{Id: id.Hex(), Label: "new"})
	require.NoError(t, err)
	require.NotZero(t, res.Code)
	require.Contains(t, res.Msg, "历史")
	require.False(t, s.QueryCache.Exists("asset_stat:parent"))
	require.NoError(t, coll.FindOne(ctx, bson.M{"_id": id, "labels": []string{"old", "new"}}).Err())
}

func TestAssetManualEditPreservesOmittedFields(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	m := s.GetAssetModel()
	asset := &model.Asset{
		Authority: "one.example.org:443", Host: "one.example.org", Port: 443,
		Source: "manual", Title: "标题", Memo: "备注", ColorTag: "blue", Labels: []string{"old"},
		Service: "https", IsHTTP: true, Server: "original", HttpStatus: "200",
		Ip: model.IP{IpV4: []model.IPV4{{IPName: "192.0.2.1"}}},
	}
	require.NoError(t, m.Insert(ctx, asset))
	meta := s.GetAssetTargetMetaModel()
	kind, value := model.ResolveAssetTarget(asset.Host, "")
	key := model.EncodeTargetID(kind, value)
	require.NoError(t, meta.EnsureForAsset(ctx, asset.Host, "", []string{"private"}))
	save := func(fields string) {
		t.Helper()
		body := `{"host":"one.example.org","port":443,"protocol":"","title":"",` + fields + `}`
		r := httptest.NewRequest("POST", "/asset/save", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		var req types.AssetSaveReq
		require.NoError(t, httpx.Parse(r, &req))
		resp, err := NewAssetSaveLogic(ctx, s).AssetSave(&req)
		require.NoError(t, err)
		require.Zero(t, resp.Code)
	}
	save(`"memo":"备注","labels":["old"]`)
	got, err := m.FindById(ctx, asset.Id.Hex())
	require.NoError(t, err)
	require.Equal(t, "blue", got.ColorTag)
	require.True(t, got.IsHTTP)
	require.Equal(t, asset.UpdateTime.UnixMilli(), got.UpdateTime.UnixMilli())
	history, err := s.GetAssetHistoryModel().FindByAssetId(ctx, asset.Id.Hex(), 0)
	require.NoError(t, err)
	require.Empty(t, history)
	save(`"labels":["new","new"]`)
	got, err = m.FindById(ctx, asset.Id.Hex())
	require.NoError(t, err)
	require.Equal(t, "备注", got.Memo)
	require.ElementsMatch(t, []string{"old", "new"}, got.Labels)
	history, err = s.GetAssetHistoryModel().FindByAssetId(ctx, asset.Id.Hex(), 0)
	require.NoError(t, err)
	require.Len(t, history, 1)
	require.Equal(t, []model.FieldChange{{Field: "labels", OldValue: "old", NewValue: "new, old"}}, history[0].Changes)
	save(`"memo":"","labels":[]`)
	got, err = m.FindById(ctx, asset.Id.Hex())
	require.NoError(t, err)
	require.Empty(t, got.Memo)
	require.Equal(t, "blue", got.ColorTag)
	parent, err := meta.FindByID(ctx, key)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"private", "old", "new"}, parent.Labels)
}

func TestAssetEditReadFailureDoesNotWrite(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	coll := s.MongoDB.Collection("asset")
	_, err := coll.InsertOne(ctx, bson.M{"host": "legacy.test", "port": 443, "authority": "legacy.test:443", "title": 123})
	require.NoError(t, err)
	_, err = NewAssetSaveLogic(ctx, s).AssetSave(&types.AssetSaveReq{Host: "legacy.test", Port: 443, Title: new("new")})
	require.Error(t, err)
	resp, err := NewAssetImportLogic(ctx, s).AssetImport(&types.AssetImportReq{Targets: []string{"legacy.test:443"}})
	require.NoError(t, err)
	// 重复导入只投影原始回执，跳过旧行且不会重新写入不兼容的字段。
	require.Zero(t, resp.Code)
	require.Equal(t, 1, resp.SkipCount)
	require.Zero(t, resp.NewCount)
	require.Zero(t, resp.ErrorCount)
	total, err := coll.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.NoError(t, coll.FindOne(ctx, bson.M{"title": 123}).Err())
}

func TestAssetDeleteValidationAndCache(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	m := s.GetAssetModel()
	row := &model.Asset{Authority: "example.test:443", Host: "example.test", Port: 443, IsHTTP: true}
	require.NoError(t, m.Insert(ctx, row))
	id := row.Id.Hex()
	missing := primitive.NewObjectID().Hex()
	s.QueryCache.Set("site_stat", 1)
	s.QueryCache.Set("asset_stat:parent", 1)
	batch := NewAssetBatchDeleteLogic(ctx, s)
	for _, ids := range [][]string{{id, "invalid"}, {id, missing}} {
		res, err := batch.AssetBatchDelete(&types.AssetBatchDeleteReq{Ids: ids})
		require.NoError(t, err)
		require.NotZero(t, res.Code)
		res, err = NewSiteLogic(ctx, s).SiteBatchDelete(&types.SiteBatchDeleteReq{Ids: ids})
		require.NoError(t, err)
		require.NotZero(t, res.Code)
		res, err = NewDomainLogic(ctx, s).DomainBatchDelete(&types.DomainBatchDeleteReq{Ids: ids})
		require.NoError(t, err)
		require.NotZero(t, res.Code)
	}
	rowAfter, err := m.FindById(ctx, id)
	require.NoError(t, err)
	require.NotNil(t, rowAfter)
	require.True(t, s.QueryCache.Exists("site_stat"))
	res, err := batch.AssetBatchDelete(&types.AssetBatchDeleteReq{Ids: []string{id, id}})
	require.NoError(t, err)
	require.Zero(t, res.Code)
	require.False(t, s.QueryCache.Exists("site_stat"))
	require.False(t, s.QueryCache.Exists("asset_stat:parent"))
	for id, code := range map[string]int{"bad": 400, id: 404} {
		res, err = NewAssetDeleteLogic(ctx, s).AssetDelete(&types.AssetDeleteReq{Id: id})
		require.NoError(t, err)
		require.Equal(t, code, res.Code)
	}
}

func TestAssetDeleteRejectsWrongView(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	row := &model.Asset{Authority: "example.test:123", Host: "example.test", Port: 123}
	require.NoError(t, s.GetAssetModel().Insert(ctx, row))
	res, err := NewSiteLogic(ctx, s).SiteDelete(&types.SiteDeleteReq{Id: row.Id.Hex()})
	require.NoError(t, err)
	require.NotZero(t, res.Code)
	res, err = NewIPLogic(ctx, s).IPDelete(&types.IPDeleteReq{IP: row.Host})
	require.NoError(t, err)
	require.Equal(t, 400, res.Code)
	res, err = NewIPLogic(ctx, s).IPBatchDelete(&types.IPBatchDeleteReq{IPs: []string{"192.0.2.1", row.Host}})
	require.NoError(t, err)
	require.Equal(t, 400, res.Code)
	res, err = NewDomainLogic(ctx, s).DomainDelete(&types.DomainDeleteReq{Id: row.Id.Hex()})
	require.NoError(t, err)
	require.NotZero(t, res.Code)
	stored, err := s.GetAssetModel().FindById(ctx, row.Id.Hex())
	require.NoError(t, err)
	require.NotNil(t, stored)
	s.QueryCache.Set("domain_stat", 1)
	res, err = NewAssetDeleteLogic(ctx, s).AssetDelete(&types.AssetDeleteReq{Id: row.Id.Hex()})
	require.NoError(t, err)
	require.Zero(t, res.Code)
	require.False(t, s.QueryCache.Exists("domain_stat"))
}

func TestDomainDeletionOnlyRemovesSelectedGroups(t *testing.T) {
	for _, batch := range []bool{false, true} {
		t.Run(fmt.Sprintf("batch=%v", batch), func(t *testing.T) {
			s := newTestSvcCtxDB(t)
			ctx := t.Context()
			s.OrganizationModel = model.NewOrganizationModel(s.MongoDB)
			coll := s.MongoDB.Collection("asset")
			selected := primitive.NewObjectID()
			_, err := coll.InsertMany(ctx, []any{
				bson.M{"_id": selected, "category": "domain", "authority": "a.invalid:443"},
				bson.M{"category": "domain", "host": "a.invalid"},
				bson.M{"domain": "a.invalid", "host": "192.0.2.1"},
				bson.M{"domain": "b.invalid", "host": "a.invalid", "authority": "a.invalid:80", "keep": true},
				bson.M{"category": "domain", "host": "b.invalid", "authority": "a.invalid:80", "keep": true},
				bson.M{"category": "domain", "host": "axinvalid", "keep": true},
				bson.M{"category": "service", "host": "a.invalid", "keep": true},
			})
			require.NoError(t, err)
			logic := NewDomainLogic(ctx, s)
			s.QueryCache.Set("domain_stat", 1)
			var res *types.BaseResp
			if batch {
				res, err = logic.DomainBatchDelete(&types.DomainBatchDeleteReq{Ids: []string{selected.Hex(), selected.Hex()}})
			} else {
				res, err = logic.DomainDelete(&types.DomainDeleteReq{Id: selected.Hex()})
			}
			require.NoError(t, err)
			require.Zero(t, res.Code)
			kept, err := coll.CountDocuments(ctx, bson.M{"keep": true})
			require.NoError(t, err)
			require.EqualValues(t, 4, kept)
			remaining, err := coll.CountDocuments(ctx, bson.M{})
			require.NoError(t, err)
			require.Equal(t, kept, remaining)
			require.False(t, s.QueryCache.Exists("domain_stat"))
			list, err := logic.DomainList(&types.DomainListReq{})
			require.NoError(t, err)
			require.Zero(t, list.Code)
			require.Equal(t, 2, list.Total)
		})
	}
}

func TestIPDeletionRequiresCompleteSelection(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	coll := s.MongoDB.Collection("asset")
	_, err := coll.InsertMany(ctx, []any{
		bson.M{"host": "192.0.2.1"},
		bson.M{"host": "multi.invalid", "ip": bson.M{"ipv4": bson.A{bson.M{"ip": "192.0.2.2"}, bson.M{"ip": "192.0.2.3"}}}},
		bson.M{"host": "192.0.2.4", "ip": bson.M{"ipv4": bson.A{bson.M{"ip": "192.0.2.5"}}}},
	})
	require.NoError(t, err)
	s.QueryCache.Set("ip_stat", 1)
	logic := NewIPLogic(ctx, s)
	check := func(want int, ips ...string) {
		t.Helper()
		res, err := logic.IPBatchDelete(&types.IPBatchDeleteReq{IPs: ips})
		require.NoError(t, err)
		require.Equal(t, want, res.Code)
	}
	check(404, "192.0.2.1", "192.0.2.99")
	check(409, "192.0.2.1", "192.0.2.2")
	check(409, "192.0.2.5")
	res, err := logic.IPDelete(&types.IPDeleteReq{IP: "192.0.2.2"})
	require.NoError(t, err)
	require.Equal(t, 409, res.Code)
	require.True(t, s.QueryCache.Exists("ip_stat"))
	count, err := coll.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 3, count)
	check(0, "192.0.2.1", "192.0.2.1", "192.0.2.2", "192.0.2.3")
	require.False(t, s.QueryCache.Exists("ip_stat"))
	check(0, "192.0.2.4", "192.0.2.5")
	count, err = coll.CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.Zero(t, count)
}
