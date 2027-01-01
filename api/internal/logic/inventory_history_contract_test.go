package logic

import (
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/internal/onlineapi"

	"github.com/stretchr/testify/require"
)

func TestImportedAssetIdentity(t *testing.T) {
	const ip = "192.0.2.7"
	const host = "a.store-front.example.com"
	t.Run("host from URL", func(t *testing.T) {
		row := onlineapi.BuildAsset(" https://"+host+":8443/path ", ip, "example.com",
			"https", "", "", "", "", "", "", 8443, "fixture")
		require.Equal(t, host, row.Host)
		require.Equal(t, host, row.Domain)
		require.Equal(t, host+":8443", row.Authority)
		require.Len(t, row.Ip.IpV4, 1)
		require.Equal(t, ip, row.Ip.IpV4[0].IPName)
	})
	t.Run("domain grouping", func(t *testing.T) {
		require.Equal(t, "example.com", resolveRootDomain(ip, host))
		require.Equal(t, ip, resolveRootDomain(ip, ""))
		require.Equal(t, "example.com", resolveRootDomain(host, "other.test"))
	})
	t.Run("missing IP", func(t *testing.T) {
		row := onlineapi.BuildAsset("https://"+host+":443/page", "", "", "https",
			"", "", "", "", "", "", 443, "fixture")
		require.Equal(t, host, row.Host)
		require.Equal(t, host+":443", row.Authority)
		require.Empty(t, row.Ip.IpV4)
	})
	t.Run("product list", func(t *testing.T) {
		row := onlineapi.BuildAsset(host, ip, "", "https",
			"", "", "", "", "", " alpha， beta ; ;gamma；delta, ", 443, "fixture")
		require.Equal(t, []string{"alpha", "beta", "gamma", "delta"}, row.App)
	})
}

func TestTaskAssetScopeMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	assets := model.NewAssetModel(db)
	for _, row := range []*model.Asset{
		{TaskId: "current", Host: "one.invalid", Authority: "one.invalid:443", Port: 443},
		{TaskId: "current", Host: "two.invalid", Authority: "two.invalid"},
		{TaskId: "other", Host: "one.invalid", Authority: "one.invalid:80", Port: 80, Labels: []string{"reviewed"}},
	} {
		require.NoError(t, assets.Insert(ctx, row))
	}
	t.Run("service totals", func(t *testing.T) {
		all, err := assets.CountByTaskId(ctx, "current")
		require.NoError(t, err)
		require.EqualValues(t, 2, all)
		services, err := assets.CountByTaskIdWithPort(ctx, "current")
		require.NoError(t, err)
		require.EqualValues(t, 1, services)
	})
	t.Run("inventory labels", func(t *testing.T) {
		view := NewAssetInventoryLogic(ctx, &svc.ServiceContext{MongoDB: db})
		page, err := view.AssetInventory(&types.AssetInventoryReq{Labels: []string{"reviewed"}})
		require.NoError(t, err)
		require.Zero(t, page.Code)
		require.EqualValues(t, 1, page.Total)
		require.Len(t, page.List, 1)
		require.Equal(t, 80, page.List[0].Port)
		require.Equal(t, []string{"reviewed"}, page.List[0].Labels)
		require.NotNil(t, AssetInventoryItem(model.Asset{}).Labels)
	})
	t.Run("delete by stored task ID", func(t *testing.T) {
		removed, err := assets.DeleteByTaskId(ctx, "current")
		require.NoError(t, err)
		require.EqualValues(t, 2, removed)
		again, err := assets.DeleteByTaskId(ctx, "current")
		require.NoError(t, err)
		require.Zero(t, again)
		remaining, err := assets.FindByTaskId(ctx, "other")
		require.NoError(t, err)
		require.Len(t, remaining, 1)
		require.Equal(t, "one.invalid:80", remaining[0].Authority)
	})
}

func TestInventoryRecordsMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	store := &svc.ServiceContext{MongoDB: db}
	const host = "fixture.invalid"
	const authority = host + ":443"
	const url = "https://" + host + "/entry"
	const task = "current"
	dir := &model.ScannerDirScanResult{
		Host: host, Authority: authority, Port: 443, URL: url, Path: "/entry", StatusCode: 200,
	}
	finding := &model.ScannerVulnerability{
		Host: host, Authority: authority, Port: 443, Url: url, PocFile: "fixture",
		VulName: "Fixture record", Severity: "low", Tags: []string{"first", "second"},
		CvssScore: 2.5, CveId: "sample-id", CweId: "sample-category",
		Remediation: "Review record", References: []string{"https://docs.invalid/"},
	}
	require.NoError(t, model.NewDirScanWriteService(db).SaveResults(ctx, task, []*model.ScannerDirScanResult{dir}))
	saved, err := model.NewVulWriteService(db).SaveVuls(ctx, task, []*model.ScannerVulnerability{finding})
	require.NoError(t, err)
	require.EqualValues(t, 1, saved.SavedCount)
	t.Run("both lists", func(t *testing.T) {
		dirs, err := NewDirScanLogic(ctx, store).GetDirScanList(&types.DirScanResultListReq{TaskId: task})
		require.NoError(t, err)
		require.Zero(t, dirs.Code)
		require.EqualValues(t, 1, dirs.Total)
		require.Len(t, dirs.List, 1)
		require.Equal(t, url, dirs.List[0].URL)
		risks, err := NewVulListLogic(ctx, store).VulList(&types.VulListReq{Host: host, Port: 443})
		require.NoError(t, err)
		require.Zero(t, risks.Code)
		require.Equal(t, 1, risks.Total)
		require.Len(t, risks.List, 1)
		require.Equal(t, url, risks.List[0].Url)
	})
	t.Run("finding metadata", func(t *testing.T) {
		rows, err := store.GetVulModel().FindByHostPort(ctx, host, 443)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		detail, err := NewVulDetailLogic(ctx, store).VulDetail(&types.VulDetailReq{Id: rows[0].Id.Hex()})
		require.NoError(t, err)
		require.Zero(t, detail.Code)
		require.NotNil(t, detail.Data)
		require.Equal(t, finding.VulName, detail.Data.VulName)
		require.Equal(t, finding.Tags, detail.Data.Tags)
		require.Equal(t, finding.CvssScore, detail.Data.CvssScore)
		require.Equal(t, finding.CveId, detail.Data.CveId)
		require.Equal(t, finding.CweId, detail.Data.CweId)
		require.Equal(t, finding.Remediation, detail.Data.Remediation)
		require.Equal(t, finding.References, detail.Data.References)
	})
}
