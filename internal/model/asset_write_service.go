package model

import (
	"context"
	"fmt"
	"time"

	"cscan/pkg/utils"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// ScannerAsset 扫描器资产数据传输对象（避免循环依赖）
type ScannerAsset struct {
	Authority                    string
	Host                         string
	Port                         int
	Category                     string
	Service                      string
	Server                       string
	Banner                       string
	Title                        string
	App                          []string
	FingerprintFindings          FingerprintFindings
	FingerprintFindingsCollected bool
	HttpStatus                   string
	HttpHeader                   string
	HttpBody                     string
	Cert                         string
	IconHash                     string
	IconData                     []byte
	Screenshot                   string
	IsCDN                        bool
	CName                        string
	IsCloud                      bool
	IsHTTP                       bool
	IPV4                         []ScannerIPInfo
	IPV6                         []ScannerIPInfo
	Source                       string
}

// ScannerIPInfo IP信息传输对象
type ScannerIPInfo struct {
	IP       string
	Location string
}

// SaveAssetsResult 资产保存结果
type SaveAssetsResult struct {
	TotalAsset      int32
	NewAsset        int32
	UpdateAsset     int32
	AttemptedWrites int32
	FailedWrites    int
	FirstWriteErr   error
}

// AssetWriteService 资产写入服务，封装完整的资产保存业务逻辑
type AssetWriteService struct {
	db              *mongo.Database
	assetModel      *AssetModel
	historyModel    *AssetHistoryModel
	diffModel       *ScanDiffModel
	targetMetaModel *AssetTargetMetaModel
	mainTaskModel   *MainTaskModel
}

// NewAssetWriteService 创建资产写入服务
func NewAssetWriteService(db *mongo.Database) *AssetWriteService {
	return &AssetWriteService{
		db:              db,
		assetModel:      NewAssetModel(db),
		historyModel:    NewAssetHistoryModel(db),
		diffModel:       NewScanDiffModel(db),
		targetMetaModel: NewAssetTargetMetaModel(db),
		mainTaskModel:   NewMainTaskModel(db),
	}
}

// SaveAssets 保存资产列表（完整业务逻辑从 RPC 层迁移）
func (s *AssetWriteService) SaveAssets(ctx context.Context, mainTaskID, orgID string, assets []*ScannerAsset) (*SaveAssetsResult, error) {
	if len(assets) == 0 {
		return &SaveAssetsResult{}, nil
	}

	seenTargets := make(map[string]struct{})
	result := &SaveAssetsResult{}
	fail := func(err error) {
		result.FailedWrites++
		if result.FirstWriteErr == nil {
			result.FirstWriteErr = err
		}
	}
	now := time.Now()

	// 任务标签传播：扫描任务配置的 tags 打到本任务发现的资产与顶层目标上，
	// 让"任务标签 → 资产标签筛选"链路生效（$addToSet 合并，不覆盖用户手工标签）
	taskTags := s.loadTaskTags(ctx, mainTaskID)

	for _, pbAsset := range assets {
		result.AttemptedWrites++
		asset := s.mapScannerAssetToModel(pbAsset, mainTaskID, orgID)
		if len(taskTags) > 0 {
			asset.Labels = mergeLabels(asset.Labels, taskTags)
		}

		// 手工登记只能来自登记入口。
		if asset.Source == "" || asset.Source == "import" {
			asset.Source = "scan"
		}

		// 处理IP信息
		s.processIPInfo(asset, pbAsset)

		// 处理CName
		if pbAsset.CName != "" {
			asset.CName = pbAsset.CName
		}

		// 设置Domain字段
		if asset.Category == "domain" || !utils.IsIPAddress(asset.Host) {
			asset.Domain = asset.Host
		}

		// 尝试继承基础域名的IP和CName
		s.inheritFromBaseDomain(ctx, asset)

		// 将新资产的 IP/Location 回填到基础域名资产
		s.backfillLocationToBaseDomain(ctx, asset)

		// 从同名无端口域名资产继承元数据（不删除域名记录）
		s.inheritFromNoPortAsset(ctx, asset)

		// 检查是否已存在
		var existing *Asset
		var err error

		if asset.Port > 0 {
			existing, err = s.assetModel.FindByHostPort(ctx, asset.Host, asset.Port)
		} else {
			existing, err = s.assetModel.FindByAuthorityOnly(ctx, asset.Authority)
		}

		if err != nil {
			// 查询失败不能等同于不存在，否则短暂的 Mongo 错误会把当前结果
			// 丢进竞争插入路径，最终既不更新旧资产也可能丢失新字段。
			fail(err)
			continue
		}
		if existing != nil && existing.PendingObservation != nil {
			if err := s.finishObservation(ctx, existing.Id, existing.PendingObservation); err != nil {
				fail(err)
				continue
			}
		}
		var event *AssetHistory
		if existing == nil {
			// 新资产
			asset.Id = primitive.NewObjectID()
			asset.CreateTime = now
			asset.UpdateTime = now
			asset.IsNewAsset = true
			asset.IsUpdated = false
			asset.FirstSeenTime = now
			asset.LastTaskId = ""
			asset.FirstSeenTaskId = mainTaskID
			asset.LastStatusChangeTime = now

			event = SnapshotFromAsset(asset, mainTaskID, now, nil)
			event.Id = primitive.NewObjectID()
			asset.PendingObservation = event
			inserted, ierr := s.assetModel.InsertIfAbsent(ctx, asset)
			if ierr != nil {
				fail(ierr)
				continue
			}
			if !inserted {
				fail(fmt.Errorf("asset inserted concurrently, retry the observation"))
				continue
			}
			result.NewAsset++
		} else {
			// 更新已存在的资产
			isDifferentTask := existing.TaskId != mainTaskID

			opts := AssetWriteOptions{
				TaskId:          mainTaskID,
				IsDifferentTask: isDifferentTask,
			}
			update, changes := BuildAssetUpdateDoc(asset, existing, opts)
			if existing.Source == "import" {
				asset.Host, asset.Domain = existing.Host, existing.Domain
			}

			asset.Id = existing.Id
			set := update["$set"].(bson.M)
			if len(changes) > 0 {
				event = SnapshotFromAsset(existing, mainTaskID, time.Now(), changes)
				event.Id = primitive.NewObjectID()
				set["pending_observation"] = event
			}
			// Do not replace a concurrent change, including a pending receipt.
			filter := bson.M{"_id": existing.Id, "pending_observation": nil, "update_time": existing.UpdateTime}
			if existing.UpdateTime.IsZero() {
				filter["update_time"] = bson.M{"$in": bson.A{nil, existing.UpdateTime}}
			}
			if stamp, ok := set["update_time"].(time.Time); ok && !stamp.Truncate(time.Millisecond).After(existing.UpdateTime) {
				set["update_time"] = existing.UpdateTime.Add(time.Millisecond)
			}
			if err := s.assetModel.updateMatched(ctx, filter, update); err != nil {
				fail(err)
				continue
			}
			if isDifferentTask {
				result.UpdateAsset++
			}
		}
		result.TotalAsset++
		if event != nil {
			if err := s.finishObservation(ctx, asset.Id, event); err != nil {
				fail(err)
				continue
			}
		}

		// 登记/刷新顶层资产 meta
		targetKey := asset.Host + "\x00" + asset.Domain
		if _, ok := seenTargets[targetKey]; ok {
			continue
		}
		seenTargets[targetKey] = struct{}{}
		if err := s.targetMetaModel.EnsureForAsset(ctx, asset.Host, asset.Domain, nil); err != nil {
			logx.Errorf("[AssetWriteService] upsert target meta host=%s fail: %v", asset.Host, err)
			continue
		}

		tType, tValue := ResolveAssetTarget(asset.Host, asset.Domain)
		if tType != "" && tValue != "" {
			targetId := EncodeTargetID(tType, tValue)
			if len(taskTags) > 0 {
				if err := s.targetMetaModel.AddLabelsToTarget(ctx, targetId, taskTags); err != nil {
					logx.Errorf("[AssetWriteService] merge target labels id=%s fail: %v", targetId, err)
				}
			}
			if err := s.targetMetaModel.UpdateLastScanTime(ctx, targetId, now); err != nil {
				logx.Errorf("[AssetWriteService] update last_scan_time id=%s fail: %v", targetId, err)
			}
		}
	}

	if result.FailedWrites > 0 {
		return result, fmt.Errorf("SaveAssets: %d/%d asset or history writes failed", result.FailedWrites, result.AttemptedWrites)
	}
	return result, nil
}

// A retry uses the stored before-image and event ID, never the new payload.
func (s *AssetWriteService) finishObservation(ctx context.Context, id primitive.ObjectID, event *AssetHistory) error {
	if event.Id.IsZero() || event.AssetId != id.Hex() {
		return fmt.Errorf("invalid pending asset observation")
	}
	if err := s.historyModel.EnsureImportHistory(ctx, event); err != nil {
		return err
	}
	kind := ScanDiffChangeAdded
	if len(event.Changes) != 0 {
		kind = ScanDiffChangeUpdated
	}
	diff := ScanDiff{
		Id: event.Id, TaskId: event.TaskId, DiffType: ScanDiffTypeAsset, ChangeType: kind,
		TargetKey: event.Authority, Summary: event.Host, Changes: event.Changes, CreateTime: event.CreateTime,
	}
	_, err := s.diffModel.coll.UpdateOne(ctx, bson.M{"_id": event.Id, "task_id": event.TaskId, "target_key": event.Authority},
		bson.M{"$setOnInsert": diff}, options.Update().SetUpsert(true))
	if err != nil {
		return err
	}
	return s.assetModel.updateMatched(ctx, bson.M{
		"_id": id,
		"$or": bson.A{bson.M{"pending_observation._id": event.Id}, bson.M{"pending_observation": nil}},
	}, bson.M{"$unset": bson.M{"pending_observation": ""}})
}

// loadTaskTags 按主任务 ID 读取任务标签。mainTaskID 非法（手动导入等场景）
// 或任务不存在时返回 nil，不阻断资产写入。
func (s *AssetWriteService) loadTaskTags(ctx context.Context, mainTaskID string) []string {
	if mainTaskID == "" {
		return nil
	}
	task, err := s.mainTaskModel.FindById(ctx, mainTaskID)
	if err != nil || task == nil || len(task.Tags) == 0 {
		return nil
	}
	return task.Tags
}

// mergeLabels 与 MongoDB $addToSet 一致，只追加不存在的值，不清理历史重复项。
func mergeLabels(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	seen := make(map[string]struct{}, len(base)+len(extra))
	out := make([]string, len(base), len(base)+len(extra))
	copy(out, base)
	for _, v := range base {
		seen[v] = struct{}{}
	}
	for _, v := range extra {
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}

// mapScannerAssetToModel 将 ScannerAsset 映射为 model.Asset
func (s *AssetWriteService) mapScannerAssetToModel(sa *ScannerAsset, mainTaskID, orgID string) *Asset {
	return &Asset{
		Authority:                    sa.Authority,
		Host:                         sa.Host,
		Port:                         sa.Port,
		Category:                     sa.Category,
		Service:                      sa.Service,
		Title:                        sa.Title,
		App:                          sa.App,
		FingerprintFindings:          append(FingerprintFindings(nil), sa.FingerprintFindings...),
		FingerprintFindingsCollected: sa.FingerprintFindingsCollected,
		HttpStatus:                   sa.HttpStatus,
		HttpHeader:                   sa.HttpHeader,
		HttpBody:                     sa.HttpBody,
		IconHash:                     sa.IconHash,
		IconHashBytes:                sa.IconData,
		Screenshot:                   sa.Screenshot,
		Server:                       sa.Server,
		Banner:                       sa.Banner,
		IsHTTP:                       sa.IsHTTP,
		TaskId:                       mainTaskID,
		Source:                       sa.Source,
		CName:                        sa.CName,
		OrgId:                        orgID,
	}
}

// processIPInfo 处理IP信息
func (s *AssetWriteService) processIPInfo(asset *Asset, sa *ScannerAsset) {
	if len(sa.IPV4) > 0 {
		for _, ip := range sa.IPV4 {
			asset.Ip.IpV4 = append(asset.Ip.IpV4, IPV4{
				IPName:   ip.IP,
				Location: ip.Location,
			})
		}
	} else if utils.IsIPv4(asset.Host) {
		asset.Ip.IpV4 = append(asset.Ip.IpV4, IPV4{
			IPName: asset.Host,
		})
	}

	if len(sa.IPV6) > 0 {
		for _, ip := range sa.IPV6 {
			asset.Ip.IpV6 = append(asset.Ip.IpV6, IPV6{
				IPName:   ip.IP,
				Location: ip.Location,
			})
		}
	} else if utils.IsIPv6(asset.Host) {
		asset.Ip.IpV6 = append(asset.Ip.IpV6, IPV6{
			IPName: asset.Host,
		})
	}
}

// inheritFromBaseDomain 尝试继承基础域名的IP和CName
func (s *AssetWriteService) inheritFromBaseDomain(ctx context.Context, asset *Asset) {
	if asset.Port > 0 && len(asset.Ip.IpV4) == 0 && len(asset.Ip.IpV6) == 0 && !utils.IsIPAddress(asset.Host) {
		baseAsset, _ := s.assetModel.FindByAuthorityOnly(ctx, asset.Host)
		if baseAsset != nil {
			asset.Ip = baseAsset.Ip
			if asset.CName == "" {
				asset.CName = baseAsset.CName
			}
			if asset.Domain == "" {
				asset.Domain = baseAsset.Domain
			}
			if asset.OrgId == "" {
				asset.OrgId = baseAsset.OrgId
			}
		}
	}
}

// backfillLocationToBaseDomain 将新资产的 IP/Location 回填到基础域名资产
func (s *AssetWriteService) backfillLocationToBaseDomain(ctx context.Context, asset *Asset) {
	if asset.Port > 0 && (len(asset.Ip.IpV4) > 0 || len(asset.Ip.IpV6) > 0) && !utils.IsIPAddress(asset.Host) {
		baseAsset, _ := s.assetModel.FindByAuthorityOnly(ctx, asset.Host)
		if baseAsset != nil && baseAsset.Source != "import" {
			needsUpdate := false

			for i, ipv4 := range baseAsset.Ip.IpV4 {
				if ipv4.Location == "" {
					for _, newIpv4 := range asset.Ip.IpV4 {
						if newIpv4.IPName == ipv4.IPName && newIpv4.Location != "" {
							baseAsset.Ip.IpV4[i].Location = newIpv4.Location
							needsUpdate = true
							break
						}
					}
				}
			}

			for i, ipv6 := range baseAsset.Ip.IpV6 {
				if ipv6.Location == "" {
					for _, newIpv6 := range asset.Ip.IpV6 {
						if newIpv6.IPName == ipv6.IPName && newIpv6.Location != "" {
							baseAsset.Ip.IpV6[i].Location = newIpv6.Location
							needsUpdate = true
							break
						}
					}
				}
			}

			if needsUpdate {
				if err := s.assetModel.UpdateWithRaw(ctx, baseAsset.Id.Hex(), bson.M{
					"$set": bson.M{"ip": baseAsset.Ip},
				}); err == nil {
					logx.Infof("[AssetWriteService] 已回填Location到基础域名资产: %s", asset.Host)
				}
			}
		}
	}
}

// inheritFromNoPortAsset 当保存带端口的域名资产时，从同名的无端口域名资产继承元数据。
// 不删除无端口资产——它是 subfinder 发现的域名记录，子域名菜单页依赖 category="domain" 的记录。
func (s *AssetWriteService) inheritFromNoPortAsset(ctx context.Context, asset *Asset) {
	if asset.Port > 0 && !utils.IsIPAddress(asset.Host) {
		noPortAsset, err := s.assetModel.FindByAuthorityOnly(ctx, asset.Host)
		if err == nil && noPortAsset != nil {
			if asset.CName == "" && noPortAsset.CName != "" {
				asset.CName = noPortAsset.CName
			}
			if asset.Domain == "" && noPortAsset.Domain != "" {
				asset.Domain = noPortAsset.Domain
			}
			if asset.OrgId == "" && noPortAsset.OrgId != "" {
				asset.OrgId = noPortAsset.OrgId
			}
			if len(asset.Ip.IpV4) == 0 && len(asset.Ip.IpV6) == 0 && (len(noPortAsset.Ip.IpV4) > 0 || len(noPortAsset.Ip.IpV6) > 0) {
				asset.Ip = noPortAsset.Ip
			}
		}
	}
}
