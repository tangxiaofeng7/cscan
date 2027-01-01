package model

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"cscan/pkg/utils"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// AssetTargetType 顶层资产类型
type AssetTargetType string

const (
	AssetTargetTypeDomain AssetTargetType = "domain"
	AssetTargetTypeIP     AssetTargetType = "ip"
)

// AssetTargetMeta 顶层资产元信息（仅存用户附加字段，业务数据仍在 {wsId}_asset / {wsId}_vul 等集合）
//
// _id 编码为 "{type}:{value}"，例如 "domain:example.com" / "ip:1.2.3.4"，
// 保证 (type, value) 全局唯一且 IP/主域名严格分开。
type AssetTargetMeta struct {
	RelatedTaskStatus    string                 `bson:"related_task_status,omitempty" json:"relatedTaskStatus,omitempty"`
	Archived             bool                   `bson:"archived,omitempty" json:"archived"`
	Registration         *InventoryRegistration `bson:"registration,omitempty" json:"registration,omitempty"`
	RegistrationRevision int64                  `bson:"registration_revision,omitempty" json:"registrationRevision"`
	SnapshotAt           map[string]time.Time   `bson:"snapshot_at,omitempty" json:"-"`
	SnapshotFailed       map[string]bool        `bson:"snapshot_failed,omitempty" json:"-"`
	Id                   string                 `bson:"_id" json:"id"`
	TargetType           string                 `bson:"target_type" json:"targetType"`
	TargetValue          string                 `bson:"target_value" json:"targetValue"`
	Labels               []string               `bson:"labels,omitempty" json:"labels"`
	Memo                 string                 `bson:"memo,omitempty" json:"memo"`
	ColorTag             string                 `bson:"color_tag,omitempty" json:"colorTag"`
	LastScanTime         time.Time              `bson:"last_scan_time,omitempty" json:"lastScanTime"`
	FirstSeenTime        time.Time              `bson:"first_seen_time,omitempty" json:"firstSeenTime"`
	TaskCount            int                    `bson:"task_count,omitempty" json:"taskCount"`
	ScanStatus           string                 `bson:"scan_status,omitempty" json:"scanStatus,omitempty"` // pending/in_progress/completed/failed/cancelled
	Source               string                 `bson:"source,omitempty" json:"source,omitempty"`          // MANUAL/INTERNAL_NETWORK/integration name
	InternalNetworkId    string                 `bson:"internal_network_id,omitempty" json:"internalNetworkId,omitempty"`
	TotalAssetServices   int                    `bson:"total_asset_services,omitempty" json:"totalAssetServices,omitempty"`
	CreateTime           time.Time              `bson:"create_time" json:"createTime"`
	UpdateTime           time.Time              `bson:"update_time" json:"updateTime"`

	// Phase 4 denormalize 字段：list 行内联 exposure/risk 气泡。
	// risk_updated_at 控制是否需要懒回填（>maxAge 或零值即转 detail 实时算并写回）。
	ExposureSubdomains  int       `bson:"exp_subdomains,omitempty" json:"expSubdomains,omitempty"`
	ExposureIps         int       `bson:"exp_ips,omitempty"        json:"expIps,omitempty"`
	ExposurePorts       int       `bson:"exp_ports,omitempty"      json:"expPorts,omitempty"`
	ExposureSites       int       `bson:"exp_sites,omitempty"      json:"expSites,omitempty"`
	ExposureIcons       int       `bson:"exp_icons,omitempty"      json:"expIcons,omitempty"`
	ExposureApps        int       `bson:"exp_apps,omitempty"       json:"expApps,omitempty"`
	ExposureDirs        int       `bson:"exp_dirs,omitempty"       json:"expDirs,omitempty"`
	ExposureJs          int       `bson:"exp_js,omitempty"         json:"expJs,omitempty"`
	ExposureScreenshots int       `bson:"exp_screenshots,omitempty" json:"expScreenshots,omitempty"`
	RiskSensitiveInfo   int       `bson:"risk_sensitive_info,omitempty" json:"riskSensitiveInfo,omitempty"`
	RiskSensitiveDir    int       `bson:"risk_sensitive_dir,omitempty"  json:"riskSensitiveDir,omitempty"`
	RiskVulnHigh        int       `bson:"risk_vuln_high,omitempty"      json:"riskVulnHigh,omitempty"`
	RiskVulnTotal       int       `bson:"risk_vuln_total,omitempty"     json:"riskVulnTotal,omitempty"`
	RiskUpdatedAt       time.Time `bson:"risk_updated_at,omitempty"      json:"riskUpdatedAt,omitempty"`
}

// EncodeTargetID 将 (type, value) 编码为 _id。RFC 3986 限定 host 不含 ':'，
// 此处再防御性 replace 以避免边界数据意外碰撞。
func EncodeTargetID(t AssetTargetType, value string) string {
	v := strings.ReplaceAll(value, ":", "_")
	return fmt.Sprintf("%s:%s", t, v)
}

// DecodeTargetID 反解 _id 得到 (type, value)。若格式非法返回错误。
func DecodeTargetID(id string) (AssetTargetType, string, error) {
	idx := strings.Index(id, ":")
	if idx <= 0 || idx == len(id)-1 {
		return "", "", errors.New("invalid target id format")
	}
	t := AssetTargetType(id[:idx])
	if t != AssetTargetTypeDomain && t != AssetTargetTypeIP {
		return "", "", fmt.Errorf("unknown target type %q", t)
	}
	return t, id[idx+1:], nil
}

type AssetTargetMetaModel struct {
	coll *mongo.Collection
}

func NewAssetTargetMetaModel(db *mongo.Database) *AssetTargetMetaModel {
	collName := "asset_target_meta"
	coll := db.Collection(collName)

	indexes := []mongo.IndexModel{
		{Keys: bson.D{{Key: "target_type", Value: 1}, {Key: "target_value", Value: 1}}},
		{Keys: bson.D{{Key: "labels", Value: 1}}},
		{Keys: bson.D{{Key: "last_scan_time", Value: -1}}},
		{Keys: bson.D{{Key: "scan_status", Value: 1}}},
		{Keys: bson.D{{Key: "source", Value: 1}}},
		{Keys: bson.D{{Key: "internal_network_id", Value: 1}}},
	}
	if err := ensureIndexes(coll, indexes); err != nil {
		logx.Errorf("[AssetTargetMetaModel] create indexes failed for %s: %T", coll.Name(), err)
	}
	return &AssetTargetMetaModel{coll: coll}
}

func (m *AssetTargetMetaModel) FindByID(ctx context.Context, id string) (*AssetTargetMeta, error) {
	var doc AssetTargetMeta
	if err := m.coll.FindOne(ctx, bson.M{"_id": id}).Decode(&doc); err != nil {
		if err == mongo.ErrNoDocuments {
			return nil, nil
		}
		return nil, err
	}
	return &doc, nil
}

func (m *AssetTargetMetaModel) FindByIDs(ctx context.Context, ids []string) ([]AssetTargetMeta, error) {
	return m.findByIDs(ctx, ids)
}

func (m *AssetTargetMetaModel) FindArchiveFlags(ctx context.Context, ids []string) ([]AssetTargetMeta, error) {
	return m.findByIDs(ctx, ids, options.Find().SetProjection(bson.M{"_id": 1, "archived": 1}))
}

func (m *AssetTargetMetaModel) findByIDs(ctx context.Context, ids []string, opts ...*options.FindOptions) ([]AssetTargetMeta, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	cursor, err := m.coll.Find(ctx, bson.M{"_id": bson.M{"$in": ids}}, opts...)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var docs []AssetTargetMeta
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}

// Upsert 创建或更新顶层资产元信息。doc.Id 与 doc.TargetType/TargetValue 必须一致；
// 调用方应通过 EncodeTargetID 构造 Id。
func (m *AssetTargetMetaModel) Upsert(ctx context.Context, doc *AssetTargetMeta) error {
	return m.upsert(ctx, doc, nil)
}

// 顶层资料直接编辑时覆盖标签，子记录归并时仅追加，同一次写入完成。
func (m *AssetTargetMetaModel) upsert(ctx context.Context, doc *AssetTargetMeta, additionalLabels []string) error {
	if doc.Id == "" {
		return errors.New("asset target meta id is empty")
	}
	if doc.TargetType != string(AssetTargetTypeDomain) && doc.TargetType != string(AssetTargetTypeIP) {
		return fmt.Errorf("invalid target type %q", doc.TargetType)
	}
	now := time.Now()
	setFields := bson.M{
		"target_type":  doc.TargetType,
		"target_value": doc.TargetValue,
		"update_time":  now,
	}
	if doc.ScanStatus != "" {
		setFields["scan_status"] = doc.ScanStatus
	}
	if doc.Source != "" {
		setFields["source"] = doc.Source
	}
	if doc.InternalNetworkId != "" {
		setFields["internal_network_id"] = doc.InternalNetworkId
	}
	if doc.TotalAssetServices > 0 {
		setFields["total_asset_services"] = doc.TotalAssetServices
	}
	if doc.Labels != nil {
		setFields["labels"] = doc.Labels
	}
	if doc.Memo != "" {
		setFields["memo"] = doc.Memo
	}
	if doc.ColorTag != "" {
		setFields["color_tag"] = doc.ColorTag
	}
	if !doc.LastScanTime.IsZero() {
		setFields["last_scan_time"] = doc.LastScanTime
	}
	if !doc.FirstSeenTime.IsZero() {
		setFields["first_seen_time"] = doc.FirstSeenTime
	}
	if doc.TaskCount > 0 {
		setFields["task_count"] = doc.TaskCount
	}
	update := bson.M{
		"$set": setFields,
		"$setOnInsert": bson.M{
			"create_time": now,
		},
	}
	if len(additionalLabels) > 0 {
		update["$addToSet"] = bson.M{"labels": bson.M{"$each": additionalLabels}}
	}
	opts := options.Update().SetUpsert(true)
	_, err := m.coll.UpdateOne(ctx, bson.M{"_id": doc.Id}, update, opts)
	return err
}

// UpsertScanTarget 扫描任务创建/启动时立即登记顶层目标（含扫描状态），
// 让资产空间搜索在任务开始即出现目标，而不是等首个资产写入。
// 已存在的目标仅刷新扫描状态，不覆盖资产推导的时间字段。
func (m *AssetTargetMetaModel) UpsertScanTarget(ctx context.Context, tType AssetTargetType, value, scanStatus string) error {
	if tType != AssetTargetTypeDomain && tType != AssetTargetTypeIP {
		return fmt.Errorf("invalid target type %q", tType)
	}
	if value == "" {
		return errors.New("target value is empty")
	}
	now := time.Now()
	update := bson.M{
		"$set": bson.M{
			"scan_status": scanStatus,
			"update_time": now,
		},
		"$setOnInsert": bson.M{
			"target_type":     string(tType),
			"target_value":    value,
			"create_time":     now,
			"first_seen_time": now,
			"last_scan_time":  now,
		},
	}
	opts := options.Update().SetUpsert(true)
	_, err := m.coll.UpdateOne(ctx, bson.M{"_id": EncodeTargetID(tType, value)}, update, opts)
	return err
}

// RegisterScanTargets 批量登记任务目标；targets 为原始 token 列表（IP/域名/URL）。
// 无法解析的类型（CIDR 等）跳过，单个失败不影响其余。
// 域名 token 归一到根域登记（ParseScanTarget），并顺带清扫历史遗留的幽灵子域目标。
func (m *AssetTargetMetaModel) RegisterScanTargets(ctx context.Context, targets []string, scanStatus string) int {
	registered := 0
	for _, raw := range targets {
		tType, value, ok := utils.ParseScanTarget(raw)
		if !ok {
			continue
		}
		if err := m.UpsertScanTarget(ctx, AssetTargetType(tType), value, scanStatus); err == nil {
			registered++
			if tType == string(AssetTargetTypeDomain) {
				m.cleanupGhostSubdomainTargets(ctx, value)
			}
		}
	}
	return registered
}

// cleanupGhostSubdomainTargets 清扫同根域下的幽灵子域目标。
// 历史版本 ParseScanTarget 未做根域归一，任务目标 www.example.com 会注册出
// domain:www.example.com；而资产写入侧 ResolveAssetTarget 永远归并到根域，
// 这类 meta 永远停留在 pending 且无资产。把用户字段（标签/备注/颜色）合并回
// 根目标后删除，保证资产空间搜索只出现根域一个目标。
func (m *AssetTargetMetaModel) cleanupGhostSubdomainTargets(ctx context.Context, root string) {
	escaped := regexp.QuoteMeta(root)
	cursor, err := m.coll.Find(ctx, bson.M{
		"target_type":  "domain",
		"archived":     bson.M{"$ne": true},
		"registration": bson.M{"$exists": false},
		"target_value": bson.M{"$regex": "\\." + escaped + "$", "$options": "i"},
	})
	if err != nil {
		return
	}
	defer cursor.Close(ctx)

	rootId := EncodeTargetID(AssetTargetTypeDomain, root)
	for cursor.Next(ctx) {
		var g AssetTargetMeta
		if err := cursor.Decode(&g); err != nil {
			logx.Errorf("[AssetTargetMetaModel] read legacy metadata: %T", err)
			continue
		}
		// 只处理可确定归属的旧占位项，保留已有资产或来源信息的记录。
		if g.TotalAssetServices > 0 || (g.ScanStatus != "" && g.ScanStatus != "pending") ||
			g.InternalNetworkId != "" || g.Source != "" || utils.GetRootDomain(g.TargetValue) != root ||
			g.Id != EncodeTargetID(AssetTargetTypeDomain, g.TargetValue) || g.Id == rootId {
			continue
		}

		// 父项不存在、用户字段冲突或写入失败时，保留原记录供后续核对。
		filter := bson.M{"_id": rootId, "target_type": "domain", "target_value": root, "archived": bson.M{"$ne": true}}
		fields := bson.M{"update_time": time.Now()}
		for name, value := range map[string]string{"memo": g.Memo, "color_tag": g.ColorTag} {
			if value != "" {
				filter[name] = bson.M{"$in": bson.A{nil, "", value}}
				fields[name] = value
			}
		}
		update := bson.M{"$set": fields}
		if len(g.Labels) > 0 {
			update["$addToSet"] = bson.M{"labels": bson.M{"$each": g.Labels}}
		}
		merged, err := m.coll.UpdateOne(ctx, filter, update)
		if err != nil {
			logx.Errorf("[AssetTargetMetaModel] merge legacy metadata: %T", err)
			continue
		}
		if merged.MatchedCount == 0 {
			continue
		}

		// 仅删除此次读取的原始版本。并发修改或新增旧版字段时不得覆盖用户数据。
		unchanged := bson.M{"$eq": bson.A{"$$ROOT", bson.M{"$literal": cursor.Current}}}
		result, err := m.coll.DeleteOne(ctx, bson.M{"_id": g.Id, "$expr": unchanged})
		if err != nil {
			logx.Errorf("[AssetTargetMetaModel] remove merged metadata: %T", err)
		} else if result.DeletedCount == 1 {
			logx.Infof("[AssetTargetMetaModel] merged legacy target %s into %s", g.Id, rootId)
		}
	}
	if err := cursor.Err(); err != nil {
		logx.Errorf("[AssetTargetMetaModel] read legacy metadata: %T", err)
	}
}

// UpdateLabels 仅更新标签
func (m *AssetTargetMetaModel) UpdateLabels(ctx context.Context, id string, labels []string) error {
	_, err := m.coll.UpdateOne(ctx,
		bson.M{"_id": id},
		bson.M{"$set": bson.M{"labels": labels, "update_time": time.Now()}})
	return err
}

func (m *AssetTargetMetaModel) AddLabel(ctx context.Context, id, label string) error {
	_, err := m.coll.UpdateOne(ctx,
		bson.M{"_id": id},
		bson.M{"$addToSet": bson.M{"labels": label}, "$set": bson.M{"update_time": time.Now()}})
	return err
}

// AddLabelsToTarget 批量合并标签到顶层目标（$addToSet $each，不覆盖既有标签）。
// 供扫描写入路径传播任务标签使用。
func (m *AssetTargetMetaModel) AddLabelsToTarget(ctx context.Context, id string, labels []string) error {
	if len(labels) == 0 {
		return nil
	}
	_, err := m.coll.UpdateOne(ctx,
		bson.M{"_id": id},
		bson.M{"$addToSet": bson.M{"labels": bson.M{"$each": labels}}, "$set": bson.M{"update_time": time.Now()}})
	return err
}

func (m *AssetTargetMetaModel) RemoveLabel(ctx context.Context, id, label string) error {
	_, err := m.coll.UpdateOne(ctx,
		bson.M{"_id": id},
		bson.M{"$pull": bson.M{"labels": label}, "$set": bson.M{"update_time": time.Now()}})
	return err
}

func (m *AssetTargetMetaModel) UpdateMemo(ctx context.Context, id, memo string) error {
	_, err := m.coll.UpdateOne(ctx,
		bson.M{"_id": id},
		bson.M{"$set": bson.M{"memo": memo, "update_time": time.Now()}})
	return err
}

func (m *AssetTargetMetaModel) UpdateColorTag(ctx context.Context, id, color string) error {
	_, err := m.coll.UpdateOne(ctx,
		bson.M{"_id": id},
		bson.M{"$set": bson.M{"color_tag": color, "update_time": time.Now()}})
	return err
}

func (m *AssetTargetMetaModel) UpdateLastScanTime(ctx context.Context, id string, t time.Time) error {
	_, err := m.coll.UpdateOne(ctx,
		bson.M{"_id": id},
		bson.M{"$set": bson.M{"last_scan_time": t, "update_time": time.Now()}})
	return err
}

// ExposureSnapshot 是 list/detail 调用方向 model 传递暴露面计数的轻量结构，
// 与 api/internal/types.AssetTargetExposureStats 同形但保持在 model 包避免循环依赖。
type ExposureSnapshot struct {
	Subdomains  int
	Ips         int
	Ports       int
	Sites       int
	Icons       int
	Apps        int
	Dirs        int
	Js          int
	Screenshots int
}

// RiskSnapshot 与 api/internal/types.AssetTargetRiskStats 同形（不含 top-N 列表字段，仅计数）。
type RiskSnapshot struct {
	SensitiveInfo int
	SensitiveDir  int
	VulnHigh      int
	VulnTotal     int
}

// UpdateDenormalized 把暴露面 + 风险计数 + risk_updated_at=now 一次性 $set 写回 meta 文档。
// 供 list 懒回填 / detail 顺带回填 / 迁移脚本调用，避免 list 行 N 次 detail 计算。
func (m *AssetTargetMetaModel) UpdateDenormalized(ctx context.Context, id string, exp ExposureSnapshot, risk RiskSnapshot) error {
	now := time.Now()
	setFields := bson.M{
		"exp_subdomains":      exp.Subdomains,
		"exp_ips":             exp.Ips,
		"exp_ports":           exp.Ports,
		"exp_sites":           exp.Sites,
		"exp_icons":           exp.Icons,
		"exp_apps":            exp.Apps,
		"exp_dirs":            exp.Dirs,
		"exp_js":              exp.Js,
		"exp_screenshots":     exp.Screenshots,
		"risk_sensitive_info": risk.SensitiveInfo,
		"risk_sensitive_dir":  risk.SensitiveDir,
		"risk_vuln_high":      risk.VulnHigh,
		"risk_vuln_total":     risk.VulnTotal,
		"risk_updated_at":     now,
		"update_time":         now,
	}
	_, err := m.coll.UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": setFields})
	return err
}

// UpdateDenormalizedWithServices 同 UpdateDenormalized，额外更新 total_asset_services。
func (m *AssetTargetMetaModel) UpdateDenormalizedWithServices(ctx context.Context, id string, exp ExposureSnapshot, risk RiskSnapshot, totalServices int) error {
	now := time.Now()
	setFields := bson.M{
		"exp_subdomains":       exp.Subdomains,
		"exp_ips":              exp.Ips,
		"exp_ports":            exp.Ports,
		"exp_sites":            exp.Sites,
		"exp_icons":            exp.Icons,
		"exp_apps":             exp.Apps,
		"exp_dirs":             exp.Dirs,
		"exp_js":               exp.Js,
		"exp_screenshots":      exp.Screenshots,
		"risk_sensitive_info":  risk.SensitiveInfo,
		"risk_sensitive_dir":   risk.SensitiveDir,
		"risk_vuln_high":       risk.VulnHigh,
		"risk_vuln_total":      risk.VulnTotal,
		"total_asset_services": totalServices,
		"risk_updated_at":      now,
		"update_time":          now,
	}
	_, err := m.coll.UpdateOne(ctx, bson.M{"_id": id}, bson.M{"$set": setFields})
	return err
}

// NeedsRefresh 判断 meta 文档是否需要重新算 denormalize 字段。
// 触发条件：risk_updated_at 零值（从未计算）、超过 maxAge（过期），
// 或 last_scan_time 晚于 risk_updated_at（资产在快照计算后有更新：扫描完成/进行中）。
// last_scan_time 由 60s 节流的资产反推同步推进，因此该信号自限频；
// 否则扫描结束后服务数/暴露面要等满 maxAge（最长 30 分钟）才刷新。
func NeedsRefresh(d *AssetTargetMeta, maxAge time.Duration) bool {
	if d == nil {
		return true
	}
	if d.RiskUpdatedAt.IsZero() {
		return true
	}
	if time.Since(d.RiskUpdatedAt) > maxAge {
		return true
	}
	return d.LastScanTime.After(d.RiskUpdatedAt)
}

func (m *AssetTargetMetaModel) Delete(ctx context.Context, id string) error {
	_, err := m.coll.DeleteOne(ctx, bson.M{"_id": id})
	return err
}

func (m *AssetTargetMetaModel) DeleteByFilter(ctx context.Context, filter bson.M) (int64, error) {
	res, err := m.coll.DeleteMany(ctx, filter)
	if err != nil {
		return 0, err
	}
	return res.DeletedCount, nil
}

// FindPage 分页查询，支持按 type/labels/scanStatus/source/internalNetworkId/关键字过滤，按指定字段降序排序。
// sortField 为空时默认 "last_scan_time"。
func (m *AssetTargetMetaModel) FindPage(ctx context.Context, targetType, query string, labels []string, page, pageSize int, sortField string, scanStatus, source, scope string, archived bool) ([]AssetTargetMeta, int64, error) {
	return m.findTargetPage(ctx, targetType, query, labels, page, pageSize, sortField, scanStatus, source, scope, archived, nil)
}

func (m *AssetTargetMetaModel) findTargetPage(ctx context.Context, targetType, query string, labels []string, page, pageSize int, sortField string, scanStatus, source, scope string, archived bool, verifiedIDs []string) ([]AssetTargetMeta, int64, error) {
	if sortField == "" {
		sortField = "last_scan_time"
	}
	filter := bson.M{}
	if targetType != "" {
		filter["target_type"] = targetType
	}
	filter["archived"] = bson.M{"$ne": true}
	if archived {
		filter["archived"] = true
	}
	var states map[string]string
	if scanStatus != "" {
		var err error
		states, err = m.LatestTargetStates(ctx, nil)
		if err != nil {
			return nil, 0, err
		}
		ids := bson.A{}
		unknown := scanStatus == "unknown" || scanStatus == "unscanned"
		for id, status := range states {
			if (unknown && status != "") || (!unknown && status == scanStatus) {
				ids = append(ids, id)
			}
		}
		op := "$in"
		if unknown {
			op = "$nin"
		}
		filter["_id"] = bson.M{op: ids}
	}
	if source != "" {
		filter["source"] = source
	}
	switch scope {
	case "unknown":
		filter["registration.network"] = bson.M{"$nin": bson.A{"internal", "external"}}
	case "internal", "external":
		filter["registration.network"] = scope
	case "":
	default:
		return nil, 0, errors.New("unknown inventory scope")
	}
	if len(labels) > 0 {
		filter["labels"] = bson.M{"$in": labels}
	}
	if query != "" {
		filter["target_value"] = bson.M{"$regex": regexp.QuoteMeta(query), "$options": "i"}
	}
	if verifiedIDs != nil {
		filter["_id"] = bson.M{"$in": verifiedIDs}
	}

	total, err := m.coll.CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, err
	}

	if page > 0 && pageSize > 0 && (total == 0 || int64(page-1) > (total-1)/int64(pageSize)) {
		return []AssetTargetMeta{}, total, nil
	}
	opts := options.Find().SetSort(bson.D{{Key: sortField, Value: -1}, {Key: "_id", Value: 1}})
	if page > 0 && pageSize > 0 {
		opts.SetSkip(int64((page - 1) * pageSize))
		opts.SetLimit(int64(pageSize))
	}

	cursor, err := m.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, 0, err
	}
	defer cursor.Close(ctx)

	var docs []AssetTargetMeta
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, 0, err
	}
	if states == nil && len(docs) > 0 {
		ids := make([]string, len(docs))
		for i := range docs {
			ids[i] = docs[i].Id
		}
		states, err = m.LatestTargetStates(ctx, ids)
		if err != nil {
			return nil, 0, err
		}
	}
	for i := range docs {
		docs[i].RelatedTaskStatus = states[docs[i].Id]
	}
	return docs, total, nil
}

// LatestTargetStates 直接读取关联任务。延迟的资产同步不会改写显示状态。
// 普通浏览只查当前页，按状态筛选时在分页之前计算。
func (m *AssetTargetMetaModel) LatestTargetStates(ctx context.Context, ids []string) (map[string]string, error) {
	match := bson.M{"target_ids": bson.M{"$type": "string"}}
	if ids != nil {
		match = bson.M{"target_ids": bson.M{"$in": ids}}
	}
	pipeline := []bson.M{
		{"$match": match},
		{"$project": bson.M{"target_ids": 1, "update_time": 1, "status": 1}},
		{"$sort": bson.D{{Key: "update_time", Value: -1}, {Key: "_id", Value: -1}}},
		{"$unwind": "$target_ids"},
		{"$match": match},
		{"$group": bson.M{"_id": "$target_ids", "status": bson.M{"$first": "$status"}}},
	}
	cur, err := m.coll.Database().Collection("maintask").Aggregate(ctx, pipeline, options.Aggregate().SetAllowDiskUse(true))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	states := map[string]string{}
	for cur.Next(ctx) {
		var row struct {
			ID     string `bson:"_id"`
			Status string
		}
		if err := cur.Decode(&row); err != nil {
			return nil, err
		}
		states[row.ID] = mapTaskStatusToScanStatus(row.Status)
	}
	return states, cur.Err()
}
