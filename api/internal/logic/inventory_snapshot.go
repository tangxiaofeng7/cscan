package logic

import (
	"time"

	"cscan/api/internal/types"
	"cscan/internal/model"
	"go.mongodb.org/mongo-driver/bson"
)

var inventorySections = []string{"services", "exposure", "risk"}

func inventorySnapshots(m *model.AssetTargetMeta) map[string]types.InventorySnapshot {
	out := make(map[string]types.InventorySnapshot, len(inventorySections))
	for _, key := range inventorySections {
		at := m.SnapshotAt[key]
		state := "fresh"
		if at.IsZero() {
			state = "unavailable"
		} else if m.SnapshotFailed[key] || time.Since(at) > assetTargetDetailDenormMaxAge || m.LastScanTime.After(at) {
			state = "stale"
		}
		out[key] = types.InventorySnapshot{State: state, UpdatedAt: tsMilli(at)}
	}
	return out
}

func (l *AssetTargetDetailLogic) markFailure(section string, err error) {
	if err != nil {
		if l.failed == nil {
			l.failed = map[string]bool{}
		}
		l.failed[section] = true
		l.Errorf("inventory %s: %v", section, err)
	}
}

func (l *AssetTargetDetailLogic) refreshSnapshot(m *model.AssetTargetMeta, persist bool) (types.AssetTargetExposureStats, types.AssetTargetRiskStats) {
	l.failed = map[string]bool{}
	kind := model.AssetTargetType(m.TargetType)
	exp := l.computeExposure(kind, m.TargetValue)
	risk := l.computeRisk(kind, m.TargetValue)
	services := l.computeTotalAssetServices(kind, m.TargetValue)
	fields := applyInventorySnapshot(m, &exp, &risk, services, l.failed, time.Now())
	if persist {
		if err := l.svcCtx.GetAssetTargetMetaModel().SaveInventoryFields(l.ctx, m.Id, fields); err != nil {
			l.Errorf("inventory snapshot write failed: %v", err)
		}
	}
	return exp, risk
}

// 失败分区保留上次成功数值和时间。来源不明的历史数值没有 snapshot_at，显示为不可用。
func applyInventorySnapshot(m *model.AssetTargetMeta, e *types.AssetTargetExposureStats, r *types.AssetTargetRiskStats, services int, failed map[string]bool, now time.Time) bson.M {
	if m.SnapshotAt == nil {
		m.SnapshotAt = map[string]time.Time{}
	}
	m.SnapshotFailed = failed
	fields := bson.M{"snapshot_failed": failed}
	for _, key := range inventorySections {
		if failed[key] {
			continue
		}
		m.SnapshotAt[key] = now
		fields["snapshot_at."+key] = now
	}
	if !failed["services"] {
		m.TotalAssetServices = services
		fields["total_asset_services"] = services
	}
	// 同时更新本次响应的两个视图，避免详情数字与列表快照矛盾。
	copyCount := func(section, field string, saved, live *int) {
		if failed[section] {
			*live = *saved
			return
		}
		*saved = *live
		fields[field] = *live
	}
	copyCount("exposure", "exp_subdomains", &m.ExposureSubdomains, &e.Subdomains)
	copyCount("exposure", "exp_ips", &m.ExposureIps, &e.Ips)
	copyCount("exposure", "exp_ports", &m.ExposurePorts, &e.Ports)
	copyCount("exposure", "exp_sites", &m.ExposureSites, &e.Sites)
	copyCount("exposure", "exp_icons", &m.ExposureIcons, &e.Icons)
	copyCount("exposure", "exp_apps", &m.ExposureApps, &e.Apps)
	copyCount("exposure", "exp_dirs", &m.ExposureDirs, &e.Dirs)
	copyCount("exposure", "exp_js", &m.ExposureJs, &e.Js)
	copyCount("exposure", "exp_screenshots", &m.ExposureScreenshots, &e.Screenshots)
	copyCount("risk", "risk_sensitive_info", &m.RiskSensitiveInfo, &r.SensitiveInfo)
	copyCount("risk", "risk_sensitive_dir", &m.RiskSensitiveDir, &r.SensitiveDir)
	copyCount("risk", "risk_vuln_high", &m.RiskVulnHigh, &r.VulnHigh)
	copyCount("risk", "risk_vuln_total", &m.RiskVulnTotal, &r.VulnTotal)
	if len(failed) == 0 {
		m.RiskUpdatedAt = now
		fields["risk_updated_at"] = now
	}
	return fields
}
