package logic

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/cache"

	"github.com/stretchr/testify/require"
)

func TestInventoryReadFailuresMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	s := &svc.ServiceContext{MongoDB: db, OrganizationModel: model.NewOrganizationModel(db), QueryCache: cache.NewLocalCache(time.Minute)}
	t.Cleanup(s.QueryCache.Stop)
	// Simulate an interrupted storage read without touching the shared server.
	failed, cancel := context.WithCancel(ctx)
	cancel()
	reads := map[string]func(context.Context) (any, error){
		"asset/port/list": func(c context.Context) (any, error) {
			return NewPortListLogic(c, s).PortList(&types.PortListReq{})
		},
		"asset/groups": func(c context.Context) (any, error) {
			return NewAssetGroupsLogic(c, s).AssetGroups(&types.AssetGroupsReq{Page: 1, PageSize: 10})
		},
		"asset/screenshots": func(c context.Context) (any, error) {
			return NewScreenshotsLogic(c, s).Screenshots(&types.ScreenshotsReq{Page: 1, PageSize: 10})
		},
		"asset/filterOptions": func(c context.Context) (any, error) {
			return NewAssetFilterOptionsLogic(c, s).AssetFilterOptions(&types.AssetFilterOptionsReq{})
		},
		"asset/site/list": func(c context.Context) (any, error) {
			return NewSiteLogic(c, s).SiteList(&types.SiteListReq{Page: 1, PageSize: 10})
		},
		"asset/site/stat": func(c context.Context) (any, error) { return NewSiteLogic(c, s).SiteStat() },
		"asset/domain/list": func(c context.Context) (any, error) {
			return NewDomainLogic(c, s).DomainList(&types.DomainListReq{Page: 1, PageSize: 10})
		},
		"asset/domain/stat": func(c context.Context) (any, error) { return NewDomainLogic(c, s).DomainStat() },
		"asset/ip/stat":     func(c context.Context) (any, error) { return NewIPLogic(c, s).IPStat() },
		"asset/fingerprints/list": func(c context.Context) (any, error) {
			return NewAssetFingerprintsListLogic(c, s).AssetFingerprintsList(&types.AssetFingerprintsListReq{})
		},
		"asset/ports/stats": func(c context.Context) (any, error) { return NewAssetPortsStatsLogic(c, s).AssetPortsStats() },
		"dashboard/changes": func(c context.Context) (any, error) {
			return NewDashboardChangesLogic(c, s).DashboardChanges(&types.DashboardChangesReq{})
		},
	}
	for name, read := range reads {
		t.Run(name, func(t *testing.T) {
			for _, step := range []struct {
				ctx  context.Context
				want int
			}{{failed, 500}, {failed, 500}, {ctx, 0}} {
				response, err := read(step.ctx)
				require.NoError(t, err)
				raw, err := json.Marshal(response)
				require.NoError(t, err)
				var status struct {
					Code *int `json:"code"`
				}
				require.NoError(t, json.Unmarshal(raw, &status))
				require.NotNil(t, status.Code)
				require.Equal(t, step.want, *status.Code)
			}
		})
	}
}
