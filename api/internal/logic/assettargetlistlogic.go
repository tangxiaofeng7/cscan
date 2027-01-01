package logic

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/utils"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
)

// 指标快照超过此期限或字段缺失时重算。归档状态和标签每次从数据库读取。
const assetTargetDenormMaxAge = 30 * time.Minute

type AssetTargetListLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetTargetListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetTargetListLogic {
	return &AssetTargetListLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// AssetTargetList 顶层资产（IP/主域名）分页列表。
func (l *AssetTargetListLogic) AssetTargetList(req *types.AssetTargetListReq) (*types.AssetTargetListResp, error) {
	req.Page, req.PageSize = normalizeListPage(req.Page, req.PageSize)
	if req.ReviewTotal != 0 && (req.ReviewTotal < 0 || req.Page != 1 || req.OrgId == "") {
		return nil, xerr.NewParamError("完整核对须指定组织并从第一页开始")
	}

	// 组织核对只收窄已有台账，不在核对期间同步或写入。
	if req.OrgId != "" {
		if req.Archived || req.Scope != "" || req.Source != "" || req.ScanStatus != "" || req.TargetType != "" || len(req.Labels) > 0 {
			return nil, xerr.NewParamError("组织核对仅支持当前台账与关键字")
		}
		meta := l.svcCtx.GetAssetTargetMetaModel()
		owners, err := meta.VerifiedTargetOwners(l.ctx, req.OrgId)
		if err != nil {
			return nil, xerr.NewServerError("无法核对组织归属")
		}
		docs, total, err := meta.FindVerifiedPage(l.ctx, owners, req.Query, req.Page, req.PageSize)
		if err != nil {
			return nil, err
		}
		list := make([]types.AssetTargetListItem, 0, len(docs))
		for _, doc := range docs {
			list = append(list, metaToItem(doc))
		}
		ok := len(req.ReviewIDs) == 0
		if !ok {
			selected, err := meta.FindByIDs(l.ctx, req.ReviewIDs)
			if err != nil {
				return nil, err
			}
			ok = owners.Covers(req.ReviewIDs, selected)
		}
		var reviewed []string
		if req.ReviewTotal > 0 {
			if !ok || total != req.ReviewTotal {
				return nil, xerr.NewParamError("台账归属或数量已发生变化，请重新核对")
			}
			reviewed, err = meta.ReviewedTargetIDs(l.ctx, owners, req.Query, total)
			if err != nil {
				return nil, xerr.NewServerError("无法完整核对台账，请重新读取")
			}
		}
		return &types.AssetTargetListResp{ServerTime: time.Now().UnixMilli(), Page: req.Page, PageSize: req.PageSize, ReviewedIDs: reviewed,
			VerifiedOrgId: req.OrgId, SelectionVerified: ok, List: list, Total: total, Msg: "success"}, nil
	}
	if len(req.ReviewIDs) > 0 {
		return nil, xerr.NewParamError("核对已选记录需要指定组织")
	}

	// 其他实例的写入无法清除本进程的整页缓存，空页也可能因恢复记录而改变。
	return l.buildList(req)
}

func (l *AssetTargetListLogic) buildList(req *types.AssetTargetListReq) (*types.AssetTargetListResp, error) {
	query := strings.TrimSpace(req.Query)
	targetType := strings.TrimSpace(req.TargetType)
	if targetType != "" && targetType != string(model.AssetTargetTypeIP) && targetType != string(model.AssetTargetTypeDomain) {
		return nil, xerr.NewParamError(fmt.Sprintf("invalid targetType %q", targetType))
	}

	detailLogic := NewAssetTargetDetailLogic(l.ctx, l.svcCtx)

	metaModel := l.svcCtx.GetAssetTargetMetaModel()
	docs, total, err := metaModel.FindPage(l.ctx, targetType, query, req.Labels, req.Page, req.PageSize, "last_scan_time", req.ScanStatus, req.Source, req.Scope, req.Archived)
	if err != nil {
		return nil, err
	}

	// 扫描流程只写 asset 集合，不落 asset_target_meta；
	// 周期性（60s 节流）从 asset 反推目标并回填，保证扫描完成后列表可见。
	if l.trySyncTargetsFromAssets(metaModel) > 0 {
		docs, total, err = metaModel.FindPage(l.ctx, targetType, query, req.Labels, req.Page, req.PageSize, "last_scan_time", req.ScanStatus, req.Source, req.Scope, req.Archived)
		if err != nil {
			return nil, err
		}
	}

	list := make([]types.AssetTargetListItem, 0, len(docs))
	for i := range docs {
		d := &docs[i]
		if req.Refresh || len(d.SnapshotAt) < 3 || len(d.SnapshotFailed) > 0 || model.NeedsRefresh(d, assetTargetDenormMaxAge) {
			detailLogic.refreshSnapshot(d, true)
		}
		list = append(list, metaToItem(*d))
	}
	return &types.AssetTargetListResp{
		ServerTime: time.Now().UnixMilli(), Code: 0, Msg: "success", Page: req.Page, PageSize: req.PageSize, Total: total, List: list,
	}, nil
}

func metaToItem(m model.AssetTargetMeta) types.AssetTargetListItem {
	labels := m.Labels
	if labels == nil {
		labels = []string{}
	}
	return types.AssetTargetListItem{
		Id:                   m.Id,
		TargetType:           m.TargetType,
		TargetValue:          m.TargetValue,
		Labels:               labels,
		Memo:                 m.Memo,
		ColorTag:             m.ColorTag,
		Archived:             m.Archived,
		Registration:         m.Registration,
		RegistrationRevision: m.RegistrationRevision,
		RelatedTaskStatus:    m.RelatedTaskStatus,
		Snapshot:             inventorySnapshots(&m),
		ScanStatus:           "unknown",
		Source:               m.Source,
		InternalNetworkId:    m.InternalNetworkId,
		TotalAssetServices:   m.TotalAssetServices,
		LastScanTime:         tsMilli(m.LastScanTime),
		FirstSeen:            tsMilli(m.FirstSeenTime),
		TaskCount:            m.TaskCount,

		ExposureSubdomains:  m.ExposureSubdomains,
		ExposureIps:         m.ExposureIps,
		ExposurePorts:       m.ExposurePorts,
		ExposureSites:       m.ExposureSites,
		ExposureIcons:       m.ExposureIcons,
		ExposureApps:        m.ExposureApps,
		ExposureDirs:        m.ExposureDirs,
		ExposureJs:          m.ExposureJs,
		ExposureScreenshots: m.ExposureScreenshots,
		RiskSensitiveInfo:   m.RiskSensitiveInfo,
		RiskSensitiveDir:    m.RiskSensitiveDir,
		RiskVulnHigh:        m.RiskVulnHigh,
		RiskVulnTotal:       m.RiskVulnTotal,
	}
}

func tsMilli(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// assetTargetSyncInterval 控制从 asset 集合反推目标回填 meta 的最小间隔，
// 避免列表 3s 轮询每次都触发全量聚合。
const assetTargetSyncInterval = 60 * time.Second

var lastAssetTargetSync atomic.Int64

// trySyncTargetsFromAssets 节流触发 syncTargetsFromAssets；未到间隔或无新增返回 0。
func (l *AssetTargetListLogic) trySyncTargetsFromAssets(metaModel *model.AssetTargetMetaModel) int {
	now := time.Now().UnixMilli()
	last := lastAssetTargetSync.Load()
	if now-last < assetTargetSyncInterval.Milliseconds() {
		return 0
	}
	if !lastAssetTargetSync.CompareAndSwap(last, now) {
		return 0
	}
	return l.syncTargetsFromAssets(metaModel)
}

// syncTargetsFromAssets 从 asset 集合反推顶层目标（IP 或根域名），
// upsert 进 asset_target_meta。返回成功写入的目标数。
// firstSeen 取该目标下最早资产时间，lastScanTime 取最新资产更新时间。
func (l *AssetTargetListLogic) syncTargetsFromAssets(metaModel *model.AssetTargetMetaModel) int {
	assetModel := l.svcCtx.GetAssetModel()
	if assetModel == nil {
		return 0
	}
	rows, err := assetModel.AggregateGroupByDomain(l.ctx)
	if err != nil || len(rows) == 0 {
		if err != nil {
			l.Logger.Errorf("[AssetTargetList] syncTargetsFromAssets aggregate fail: %T", err)
		}
		return 0
	}

	type targetAcc struct {
		tType     model.AssetTargetType
		value     string
		firstSeen time.Time
		lastScan  time.Time
	}
	acc := make(map[string]*targetAcc)
	for i := range rows {
		row := &rows[i]
		if row.Host == "" {
			continue
		}
		var tType model.AssetTargetType
		var value string
		if utils.IsIPAddress(row.Host) {
			tType, value = model.AssetTargetTypeIP, row.Host
		} else {
			root := resolveRootDomain(row.Host, row.Domain)
			if root == "" {
				continue
			}
			tType, value = model.AssetTargetTypeDomain, root
		}
		id := model.EncodeTargetID(tType, value)
		t, ok := acc[id]
		if !ok {
			t = &targetAcc{tType: tType, value: value, firstSeen: row.CreateTime, lastScan: row.UpdateTime}
			acc[id] = t
			continue
		}
		if row.CreateTime.Before(t.firstSeen) {
			t.firstSeen = row.CreateTime
		}
		if row.UpdateTime.After(t.lastScan) {
			t.lastScan = row.UpdateTime
		}
	}

	synced := 0
	for _, t := range acc {
		if t.firstSeen.IsZero() {
			t.firstSeen = time.Now()
		}
		if t.lastScan.IsZero() {
			t.lastScan = t.firstSeen
		}
		doc := &model.AssetTargetMeta{
			Id:            model.EncodeTargetID(t.tType, t.value),
			TargetType:    string(t.tType),
			TargetValue:   t.value,
			Source:        "auto",
			FirstSeenTime: t.firstSeen,
			LastScanTime:  t.lastScan,
		}
		if err := metaModel.Upsert(l.ctx, doc); err != nil {
			l.Logger.Errorf("[AssetTargetList] sync upsert fail: %T", err)
			continue
		}
		synced++
	}
	if synced > 0 {
		l.Logger.Infof("[AssetTargetList] synced %d targets from assets", synced)
	}
	return synced
}
