package notification

import (
	"context"

	"cscan/internal/model"
	"cscan/pkg/notify"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

// collectHighRiskInfo 收集任务的高危信息。
func collectHighRiskInfo(ctx context.Context, db *mongo.Database, mainTaskId string, configs []notify.ConfigItem) *notify.HighRiskInfo {
	hasHighRiskFilter := false
	hasNewAssetNotify := false
	newRiskEnabled := false
	fixedEnabled := false
	var allFingerprints []string
	var allPorts []int
	var allSeverities []string

	for _, cfg := range configs {
		f := cfg.HighRiskFilter
		if f == nil || !f.Enabled {
			continue
		}
		hasHighRiskFilter = true
		allFingerprints = append(allFingerprints, f.HighRiskFingerprints...)
		allPorts = append(allPorts, f.HighRiskPorts...)
		allSeverities = append(allSeverities, f.HighRiskPocSeverities...)
		if f.NewAssetNotify {
			hasNewAssetNotify = true
		}
		if f.NewRiskNotifyEnabled() {
			newRiskEnabled = true
		}
		if f.FixedNotifyEnabled() {
			fixedEnabled = true
		}
	}

	if !hasHighRiskFilter {
		return nil
	}

	info := &notify.HighRiskInfo{
		HighRiskFingerprints:  []string{},
		HighRiskPorts:         []int{},
		HighRiskVulSeverities: make(map[string]int),
	}

	assetModel := model.NewAssetModel(db)

	// 当前标签和旧指纹来自同一批任务资产，按展示名匹配并去重。
	if len(allFingerprints) > 0 || len(allPorts) > 0 {
		assets, err := assetModel.FindByTaskId(ctx, mainTaskId)
		if err == nil {
			labels := notify.NewLabelFilter(allFingerprints)
			portSet := make(map[int]bool, len(allPorts))
			for _, p := range allPorts {
				portSet[p] = true
			}
			for _, a := range assets {
				info.HighRiskFingerprints = labels.AppendMatches(info.HighRiskFingerprints, a.App, a.Fingerprints)
				if portSet[a.Port] {
					info.HighRiskPorts = append(info.HighRiskPorts, a.Port)
					delete(portSet, a.Port)
				}
			}
		}
	}

	// 高危漏洞统计
	if len(allSeverities) > 0 {
		vulModel := model.NewVulModel(db)
		vuls, err := vulModel.Find(ctx, bson.M{"task_id": mainTaskId}, 0, 0)
		if err == nil {
			sevSet := make(map[string]bool, len(allSeverities))
			for _, s := range allSeverities {
				sevSet[s] = true
			}
			for _, v := range vuls {
				if sevSet[v.Severity] {
					info.HighRiskVulSeverities[v.Severity]++
					info.HighRiskVulCount++
				}
			}
		}
	}

	// 新资产数量 + 明细
	if hasNewAssetNotify {
		diffModel := model.NewScanDiffModel(db)
		if added, err := diffModel.CountByTaskIdAndType(ctx, mainTaskId, model.ScanDiffTypeAsset, model.ScanDiffChangeAdded); err == nil {
			info.NewAssetCount = int(added)
		}
		docs, total, err := diffModel.FindByTaskId(ctx, mainTaskId, model.ScanDiffTypeAsset, model.ScanDiffChangeAdded, 1, 0)
		if err == nil {
			list := make([]notify.AssetSummary, 0, len(docs))
			for _, d := range docs {
				list = append(list, notify.AssetSummary{
					Authority:     d.TargetKey,
					FirstSeenTime: notify.FormatTime(d.CreateTime),
				})
			}
			if total > int64(len(list)) || int64(len(list)) > notify.MaxDetailItems {
				info.NewAssetTruncated = true
			}
			if len(list) > notify.MaxDetailItems {
				list = list[:notify.MaxDetailItems]
			}
			info.NewAssetList = list
		}
	}

	// 新风险明细
	if newRiskEnabled {
		diffModel := model.NewScanDiffModel(db)
		docs, _, err := diffModel.FindByTaskId(ctx, mainTaskId, model.ScanDiffTypeVul, model.ScanDiffChangeAdded, 1, 0)
		if err == nil {
			list := make([]notify.RiskSummary, 0, len(docs))
			for _, d := range docs {
				list = append(list, notify.RiskSummary{
					Kind:          "vuln",
					Severity:      d.Severity,
					Name:          d.Summary,
					Target:        d.TargetKey,
					FirstSeenTime: notify.FormatTime(d.CreateTime),
				})
			}
			info.NewRisks = list
		}
	}

	// 已修复漏洞数
	if fixedEnabled {
		vulModel := model.NewVulModel(db)
		if n, err := vulModel.Count(ctx, bson.M{"task_id": mainTaskId, "status": "fixed"}); err == nil {
			info.FixedVulCount = int(n)
		}
	}

	logx.Infof("[Notification] HighRiskInfo collected: mainTaskId=%s, newAsset=%d, newAssetList=%d, newRisks=%d, fixedVul=%d",
		mainTaskId, info.NewAssetCount, len(info.NewAssetList), len(info.NewRisks), info.FixedVulCount)

	return info
}
