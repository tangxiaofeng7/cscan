package logic

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"cscan/api/internal/logic/common"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// isValidImageBytes 检查二进制数据是否为有效的图片格式（通过魔数判断）
func isValidImageBytes(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	// PNG: 89 50 4E 47
	if data[0] == 0x89 && data[1] == 0x50 && data[2] == 0x4E && data[3] == 0x47 {
		return true
	}
	// JPEG: FF D8 FF
	if data[0] == 0xFF && data[1] == 0xD8 && data[2] == 0xFF {
		return true
	}
	// GIF: 47 49 46 38
	if data[0] == 0x47 && data[1] == 0x49 && data[2] == 0x46 && data[3] == 0x38 {
		return true
	}
	// ICO: 00 00 01 00 or 00 00 02 00
	if data[0] == 0x00 && data[1] == 0x00 && (data[2] == 0x01 || data[2] == 0x02) && data[3] == 0x00 {
		return true
	}
	// BMP: 42 4D
	if data[0] == 0x42 && data[1] == 0x4D {
		return true
	}
	// WebP: RIFF....WEBP
	if len(data) >= 12 && data[0] == 0x52 && data[1] == 0x49 && data[2] == 0x46 && data[3] == 0x46 &&
		data[8] == 0x57 && data[9] == 0x45 && data[10] == 0x42 && data[11] == 0x50 {
		return true
	}
	// SVG: 以 '<svg' 或 '<?xml' 开头（文本格式）
	if data[0] == '<' {
		header := strings.ToLower(string(data[:min(len(data), 100)]))
		if strings.HasPrefix(header, "<svg") || (strings.HasPrefix(header, "<?xml") && strings.Contains(header, "<svg")) {
			return true
		}
	}
	return false
}

// formatTimeIfNotZero 格式化时间，如果是零值则返回空字符串
func formatTimeIfNotZero(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

// cleanAppName 清理指纹名称，去掉类似 [custom(xxx)] 的后缀
func cleanAppName(app string) string {
	// 匹配 [xxx] 或 [xxx(yyy)] 格式的后缀并去掉
	re := regexp.MustCompile(`\s*\[.*\]\s*$`)
	return strings.TrimSpace(re.ReplaceAllString(app, ""))
}

// sortMapToStatItems 将 map 转换为排序后的 StatItem 列表
func sortMapToStatItems(m map[string]int, limit int) []types.StatItem {
	type kv struct {
		Key   string
		Value int
	}
	var sorted []kv
	for k, v := range m {
		sorted = append(sorted, kv{k, v})
	}
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Value == sorted[j].Value {
			return sorted[i].Key < sorted[j].Key
		}
		return sorted[i].Value > sorted[j].Value
	})

	result := make([]types.StatItem, 0, limit)
	for i, item := range sorted {
		if i >= limit {
			break
		}
		result = append(result, types.StatItem{Name: item.Key, Count: item.Value})
	}
	return result
}

// sortMapToStatItemsInt 将 int key 的 map 转换为排序后的 StatItem 列表
func sortMapToStatItemsInt(m map[int]int, limit int) []types.StatItem {
	type kv struct {
		Key   int
		Value int
	}
	var sorted []kv
	for k, v := range m {
		sorted = append(sorted, kv{k, v})
	}
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].Value == sorted[j].Value {
			return sorted[i].Key < sorted[j].Key
		}
		return sorted[i].Value > sorted[j].Value
	})

	result := make([]types.StatItem, 0, limit)
	for i, item := range sorted {
		if i >= limit {
			break
		}
		result = append(result, types.StatItem{Name: strconv.Itoa(item.Key), Count: item.Value})
	}
	return result
}

// parseQuerySyntax 解析查询语法
// 支持格式: port=80 && service=http || title="test"
// 如果查询不包含 = 语法，则作为模糊搜索匹配 host/title/domain/service/authority
func parseQuerySyntax(query string, filter bson.M) {
	query = strings.TrimSpace(query)
	if query == "" {
		return
	}

	// 如果不包含 = 号，则视为普通文本模糊搜索
	if !strings.Contains(query, "=") {
		// 修复 M-18：转义正则元字符，防止 ReDoS
		escQ := regexp.QuoteMeta(query)
		filter["$or"] = []bson.M{
			{"host": bson.M{"$regex": escQ, "$options": "i"}},
			{"authority": bson.M{"$regex": escQ, "$options": "i"}},
			{"title": bson.M{"$regex": escQ, "$options": "i"}},
			{"domain": bson.M{"$regex": escQ, "$options": "i"}},
			{"service": bson.M{"$regex": escQ, "$options": "i"}},
		}
		return
	}

	// 简单解析：支持 field=value 格式，多个条件用 && 连接
	// 例如: port=80 && service=http && title=test
	conditions := strings.Split(query, "&&")
	for _, cond := range conditions {
		cond = strings.TrimSpace(cond)
		if cond == "" {
			continue
		}

		// 解析 field=value 或 field="value"
		parts := strings.SplitN(cond, "=", 2)
		if len(parts) != 2 {
			continue
		}

		field := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		// 去除引号
		value = strings.Trim(value, "\"'")

		// 映射字段名
		switch strings.ToLower(field) {
		case "port":
			if port, err := strconv.Atoi(value); err == nil {
				filter["port"] = port
			}
		case "host", "ip":
			filter["host"] = bson.M{"$regex": regexp.QuoteMeta(value), "$options": "i"}
		case "service", "protocol":
			filter["service"] = bson.M{"$regex": regexp.QuoteMeta(value), "$options": "i"}
		case "title":
			filter["title"] = bson.M{"$regex": regexp.QuoteMeta(value), "$options": "i"}
		case "app", "finger", "fingerprint":
			filter["app"] = bson.M{"$regex": regexp.QuoteMeta(cleanAppName(value)), "$options": "i"}
		case "status", "httpstatus":
			filter["status"] = value
		case "domain":
			filter["domain"] = bson.M{"$regex": regexp.QuoteMeta(value), "$options": "i"}
		case "banner":
			filter["banner"] = bson.M{"$regex": regexp.QuoteMeta(value), "$options": "i"}
		}
	}
}

type AssetListLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetListLogic {
	return &AssetListLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AssetListLogic) AssetList(req *types.AssetListReq) (resp *types.AssetListResp, err error) {
	// 外部请求的零值沿用接口默认值，不能触发模型层的全量查询。
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	req.Page, req.PageSize = normalizeListPage(req.Page, req.PageSize)
	l.Logger.Infof("AssetList查询: page=%d, pageSize=%d", req.Page, req.PageSize)

	// 构建查询条件
	filter := bson.M{}

	// 如果有语法查询，解析语法
	if req.Query != "" {
		parseQuerySyntax(req.Query, filter)
	}

	// 独立筛选条件：无论是否有 query 都生效，且不覆盖 parseQuerySyntax 已设置的字段
	if req.Host != "" {
		if _, exists := filter["host"]; !exists {
			filter["host"] = bson.M{"$regex": regexp.QuoteMeta(req.Host), "$options": "i"}
		}
	}
	if req.Port > 0 {
		if _, exists := filter["port"]; !exists {
			filter["port"] = req.Port
		}
	} else {
		// 端口为空(port=0)的资产不应该出现在端口列表中
		if _, exists := filter["port"]; !exists {
			filter["port"] = bson.M{"$gt": 0}
		}
	}
	if req.Service != "" {
		if _, exists := filter["service"]; !exists {
			filter["service"] = bson.M{"$regex": regexp.QuoteMeta(req.Service), "$options": "i"}
		}
	}
	if req.Title != "" {
		if _, exists := filter["title"]; !exists {
			filter["title"] = bson.M{"$regex": regexp.QuoteMeta(req.Title), "$options": "i"}
		}
	}
	if req.App != "" {
		if _, exists := filter["app"]; !exists {
			cleanedApp := cleanAppName(req.App)
			filter["app"] = bson.M{"$regex": regexp.QuoteMeta(cleanedApp), "$options": "i"}
		}
	}
	if req.HttpStatus != "" {
		if _, exists := filter["status"]; !exists {
			filter["status"] = req.HttpStatus
		}
	}
	if req.IconHash != "" {
		if _, exists := filter["icon_hash"]; !exists {
			filter["icon_hash"] = req.IconHash
		}
	}

	// 只看新资产（旧路径：new 标记，保留兼容）
	if req.OnlyNew {
		filter["new"] = true
	}
	// T1.2: 新增窗口筛选 —— 基于 first_seen_time 的"近 N 天新增"口径，解决 G1（new 永久 true 造成虚高）。
	// new 旧路径保留兼容；NewWithinDays=0 表示不过滤。
	if req.NewWithinDays > 0 {
		cutoff := time.Now().AddDate(0, 0, -req.NewWithinDays)
		filter["first_seen_time"] = bson.M{"$gte": cutoff}
	}
	// 只看有更新
	if req.OnlyUpdated {
		filter["update"] = true
	}
	// 时间范围筛选：最近N天内更新的资产
	if req.UpdatedWithinDays > 0 {
		cutoffTime := time.Now().AddDate(0, 0, -req.UpdatedWithinDays)
		filter["last_status_change_time"] = bson.M{"$gte": cutoffTime}
		// 同时要求是已更新状态
		filter["update"] = true
	}
	// 排除CDN/Cloud资产
	if req.ExcludeCdn {
		filter["cdn"] = bson.M{"$ne": true}
		filter["cloud"] = bson.M{"$ne": true}
	}
	// 按组织筛选
	if req.OrgId != "" {
		filter["org_id"] = req.OrgId
	}
	filter = constrainTokenRows(l.ctx, filter)

	var total int64
	var assets []model.Asset

	assetModel := l.svcCtx.GetAssetModel()

	total, err = assetModel.Count(l.ctx, filter)
	if err != nil {
		return &types.AssetListResp{Code: 500, Msg: "查询失败"}, nil
	}

	// 查询列表 - 支持按风险评分排序
	if req.SortByRisk {
		assets, err = assetModel.FindByRiskScore(l.ctx, filter, req.Page, req.PageSize, false)
	} else {
		sortField := "update_time"
		if !req.SortByUpdate {
			sortField = "create_time"
		}
		assets, err = assetModel.FindWithSort(l.ctx, filter, req.Page, req.PageSize, sortField)
	}
	if err != nil {
		return &types.AssetListResp{Code: 500, Msg: "查询失败"}, nil
	}

	orgNameMap, err := common.LoadAssetOrgMap(l.ctx, l.svcCtx, assets)
	if err != nil {
		return &types.AssetListResp{Code: xerr.ServerError, Msg: "组织信息查询失败", List: []types.Asset{}}, nil
	}

	// 转换响应
	list := make([]types.Asset, 0, len(assets))
	for _, a := range assets {
		// 获取归属地信息
		location := ""
		if len(a.Ip.IpV4) > 0 && a.Ip.IpV4[0].Location != "" {
			location = a.Ip.IpV4[0].Location
		}

		// 构建IP信息
		var ipInfo *types.IPInfo
		if len(a.Ip.IpV4) > 0 || len(a.Ip.IpV6) > 0 {
			ipInfo = &types.IPInfo{}
			for _, ipv4 := range a.Ip.IpV4 {
				ipInfo.IPV4 = append(ipInfo.IPV4, types.IPV4Info{
					IP:       ipv4.IPName,
					Location: ipv4.Location,
				})
			}
			for _, ipv6 := range a.Ip.IpV6 {
				ipInfo.IPV6 = append(ipInfo.IPV6, types.IPV6Info{
					IP:       ipv6.IPName,
					Location: ipv6.Location,
				})
			}
		}

		// 将 IconHashBytes 转换为 base64（仅当是有效图片数据时）
		iconData := ""
		if len(a.IconHashBytes) > 0 && isValidImageBytes(a.IconHashBytes) {
			iconData = base64.StdEncoding.EncodeToString(a.IconHashBytes)
		}

		list = append(list, types.Asset{
			Id:        a.Id.Hex(),
			Authority: a.Authority,
			Host:      a.Host,
			Port:      a.Port,
			Category:  a.Category,
			Service:   a.Service,
			Title:     a.Title,
			// 同一技术的来源后缀变体折叠为一条展示（前端 TechTag 再做归一化展示）
			App:                  model.MergeAppsDedup(nil, a.App),
			HttpStatus:           a.HttpStatus,
			HttpHeader:           a.HttpHeader,
			HttpBody:             a.HttpBody,
			Banner:               a.Banner,
			IconHash:             a.IconHash,
			IconData:             iconData,
			Screenshot:           a.Screenshot,
			Location:             location,
			IP:                   ipInfo,
			IsCDN:                a.IsCDN,
			IsCloud:              a.IsCloud,
			IsNew:                a.IsNewAsset,
			IsUpdated:            a.IsUpdated,
			CreateTime:           a.CreateTime.Local().Format("2006-01-02 15:04:05"),
			UpdateTime:           a.UpdateTime.Local().Format("2006-01-02 15:04:05"),
			LastStatusChangeTime: formatTimeIfNotZero(a.LastStatusChangeTime),
			FirstSeenTaskId:      a.FirstSeenTaskId,
			// 组织信息
			OrgId:   a.OrgId,
			OrgName: orgNameMap[a.OrgId],
			// 新增字段 - 风险评分
			RiskScore: a.RiskScore,
			RiskLevel: a.RiskLevel,
		})
	}

	return &types.AssetListResp{
		Code:  0,
		Msg:   "success",
		Total: int(total),
		List:  list,
	}, nil
}

type AssetStatLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetStatLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetStatLogic {
	return &AssetStatLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AssetStatLogic) AssetStat(req *types.AssetStatReq) (resp *types.AssetStatResp, err error) {
	if req == nil {
		req = &types.AssetStatReq{}
	}
	attackSurfaceData, err := buildAttackSurfaceStatData(l.ctx, l.svcCtx, req.TargetId)
	if err != nil {
		return nil, err
	}

	return &types.AssetStatResp{
		Code: 0,
		Msg:  "success",
		Data: attackSurfaceData,
	}, nil
}

// AssetDeleteLogic 单个删除
type AssetDeleteLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetDeleteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetDeleteLogic {
	return &AssetDeleteLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AssetDeleteLogic) AssetDelete(req *types.AssetDeleteReq) (resp *types.BaseResp, err error) {
	return deleteAssetSelection(l.ctx, l.svcCtx, []string{req.Id}, bson.M{}, "资产"), nil
}

// AssetBatchDeleteLogic 批量删除
type AssetBatchDeleteLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetBatchDeleteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetBatchDeleteLogic {
	return &AssetBatchDeleteLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AssetBatchDeleteLogic) AssetBatchDelete(req *types.AssetBatchDeleteReq) (resp *types.BaseResp, err error) {
	if len(req.Ids) == 0 {
		return &types.BaseResp{Code: 400, Msg: "请选择要删除的资产"}, nil
	}

	return deleteAssetSelection(l.ctx, l.svcCtx, req.Ids, bson.M{}, "资产"), nil
}

// AssetImportLogic 导入资产
type AssetImportLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetImportLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetImportLogic {
	return &AssetImportLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Validate a manual import's ownership once, before writing any rows. Old
// requests without attribution keep their original permissions and behavior.
func (l *AssetImportLogic) importOwnership(req *types.AssetImportReq) *types.AssetImportResp {
	if req.OrgId == "" && req.TaskId == "" && req.BusinessApp == "" && len(req.AddressBindings) == 0 {
		return nil
	}
	if !canManageBusinessApps(l.ctx, l.svcCtx.UserModel) {
		return &types.AssetImportResp{Code: 403, Msg: "仅允许内置管理员设置资产归属"}
	}
	validID := func(raw string) bool {
		id, err := primitive.ObjectIDFromHex(raw)
		return err == nil && !id.IsZero() && id.Hex() == raw
	}
	if !validID(req.OrgId) || (req.TaskId != "" && !validID(req.TaskId)) {
		return &types.AssetImportResp{Code: 400, Msg: "请选择有效的组织和任务"}
	}
	org, err := l.svcCtx.OrganizationModel.FindById(l.ctx, req.OrgId)
	if err != nil {
		return &types.AssetImportResp{Code: 500, Msg: "无法核对组织"}
	}
	if org == nil || org.Status != model.StatusEnable || (req.BusinessApp != "" && !slices.Contains(org.BusinessApps, req.BusinessApp)) {
		return &types.AssetImportResp{Code: 400, Msg: "组织不可用或业务应用未在该组织登记"}
	}
	if req.TaskId != "" {
		task, err := l.svcCtx.GetMainTaskModel().FindById(l.ctx, req.TaskId)
		if err != nil {
			return &types.AssetImportResp{Code: 500, Msg: "无法核对任务"}
		}
		if task == nil || task.OrgId != req.OrgId {
			return &types.AssetImportResp{Code: 400, Msg: "所选任务不属于该组织"}
		}
	}
	return nil
}

// Validate the complete set before the first insert. An association belongs
// only to an explicitly annotated target, never to its batch or its task.
func importAddressBindings(req *types.AssetImportReq) (map[string]model.IPV4, error) {
	if len(req.AddressBindings) == 0 {
		return nil, nil
	}
	targets := make(map[string]bool, len(req.Targets))
	for _, raw := range req.Targets {
		targets[strings.TrimSpace(raw)] = true
	}
	bindings := make(map[string]model.IPV4, len(req.AddressBindings))
	owners := make(map[string]string)
	for i, binding := range req.AddressBindings {
		target := strings.TrimSpace(binding.Target)
		host, _, _, err := parseTarget(target)
		host = strings.ToLower(host)
		if !targets[target] || err != nil || net.ParseIP(host) != nil || strings.Trim(host, ".0123456789") == "" {
			return nil, fmt.Errorf("第 %d 条 IP 关联需要指定本批次的域名或域名网址", i+1)
		}
		addr, err := netip.ParseAddr(binding.IP)
		if err != nil || !addr.Is4() {
			return nil, fmt.Errorf("第 %d 条 IP 关联的 IPv4 地址无效", i+1)
		}
		if prev, ok := owners[host]; ok && prev != binding.IP {
			return nil, fmt.Errorf("第 %d 条 IP 关联与同一域名的其他记录冲突", i+1)
		}
		owners[host] = binding.IP
		octets := addr.As4()
		bindings[target] = model.IPV4{IPName: binding.IP, IPInt: binary.BigEndian.Uint32(octets[:])}
	}
	return bindings, nil
}

func (l *AssetImportLogic) AssetImport(req *types.AssetImportReq) (resp *types.AssetImportResp, err error) {
	if len(req.Targets) == 0 {
		return &types.AssetImportResp{Code: 400, Msg: "请输入要导入的目标"}, nil
	}
	if rejected := l.importOwnership(req); rejected != nil {
		return rejected, nil
	}
	bindings, err := importAddressBindings(req)
	if err != nil {
		return &types.AssetImportResp{Code: 400, Msg: err.Error()}, nil
	}

	assetModel := l.svcCtx.GetAssetModel()
	metaModel := l.svcCtx.GetAssetTargetMetaModel()
	historyModel := l.svcCtx.GetAssetHistoryModel()

	resp = &types.AssetImportResp{Rows: make([]types.AssetImportRow, 0, len(req.Targets))}
	finish := func(asset *model.Asset, index int, status string) {
		first := asset.PendingImport
		if asset.Source != "import" || first.Source != "import" || first.Id.IsZero() || first.AssetId != asset.Id.Hex() {
			resp.Rows = append(resp.Rows, types.AssetImportRow{Index: index, Status: "failed", Message: "无法确认首次历史归属，请核对原记录"})
			return
		}
		err := historyModel.EnsureImportHistory(l.ctx, first)
		if err == nil {
			err = upsertAssetTargetMeta(l.ctx, metaModel, first.Host, first.Domain, nil)
		}
		if err == nil {
			err = assetModel.CompleteImport(l.ctx, asset)
		}
		row := types.AssetImportRow{Index: index, Status: status}
		if err != nil {
			l.Logger.Errorf("[AssetImport] history pending: %T", err)
			row.Status, row.Message = "pending", "主记录已保存，首次历史或目标资料尚未确认。重试只补齐原记录，保留原归属和地址关联"
		} else if status == "repaired" {
			row.Message = "已补齐原记录，保留原归属和地址关联"
		}
		resp.Rows = append(resp.Rows, row)
		invalidateAssetTargetCaches(l.svcCtx, "")
	}

	targetRows := make(map[string][]int)
	for index, target := range req.Targets {
		target = strings.TrimSpace(target)
		if target == "" {
			continue
		}
		host, port, scheme, err := parseTarget(target)
		if err == nil && model.InvalidInventoryAddress(host) {
			err = fmt.Errorf("无效的数字地址，请填写完整的 IP 地址")
		}
		if err != nil {
			resp.Rows = append(resp.Rows, types.AssetImportRow{Index: index, Status: "failed", Message: err.Error()})
			continue
		}

		now := time.Now()
		authority := host + ":" + strconv.Itoa(port)
		asset := &model.Asset{
			CreateTime: now, UpdateTime: now, IsNewAsset: true,
			Authority:      authority,
			Host:           host,
			Port:           port,
			Service:        scheme,
			IsHTTP:         scheme == "http" || scheme == "https",
			Source:         "import",
			OrgId:          req.OrgId,
			BusinessTaskID: &req.TaskId,
			BusinessApp:    req.BusinessApp,
		}
		if bound, ok := bindings[target]; ok {
			asset.Ip.IpV4 = []model.IPV4{bound}
		}
		if net.ParseIP(host) == nil {
			asset.Domain = host
		}

		saved, err := assetModel.InsertPendingImport(l.ctx, asset, "")
		if err != nil {
			resp.Rows = append(resp.Rows, types.AssetImportRow{Index: index, Status: "failed", Message: "保存失败"})
			continue
		}
		switch {
		case saved.Id == asset.Id:
			resp.AssetIds = append(resp.AssetIds, saved.Id.Hex())
			finish(saved, index, "created")
		case saved.PendingImport != nil && saved.Source == "import":
			finish(saved, index, "repaired")
		default:
			resp.Rows = append(resp.Rows, types.AssetImportRow{Index: index, Status: "skipped"})
		}
		position := len(resp.Rows) - 1
		if resp.Rows[position].Status != "failed" {
			resp.Rows[position].TargetArchive = "unknown"
			kind, value := model.ResolveAssetTarget(saved.Host, saved.Domain)
			if kind == "" || value == "" {
				continue
			}
			id := model.EncodeTargetID(kind, value)
			targetRows[id] = append(targetRows[id], position)
		}
	}

	// 只读一次归档状态，不恢复目标，不改变已确认的写入及重试结果。
	ids := make([]string, 0, len(targetRows))
	for id := range targetRows {
		ids = append(ids, id)
	}
	if targets, err := metaModel.FindArchiveFlags(l.ctx, ids); err != nil {
		l.Error("[AssetImport] could not confirm archive status")
	} else {
		for _, target := range targets {
			state := ""
			if target.Archived {
				state = "archived"
			}
			for _, pos := range targetRows[target.Id] {
				resp.Rows[pos].TargetArchive = state
			}
		}
	}
	summarizeAssetImport(resp)
	return resp, nil
}

func summarizeAssetImport(resp *types.AssetImportResp) {
	resp.Total = len(resp.Rows)
	for _, row := range resp.Rows {
		switch row.Status {
		case "created":
			resp.NewCount++
		case "skipped":
			resp.SkipCount++
		case "pending":
			resp.PendingCount++
		case "repaired":
			resp.RepairedCount++
		default:
			resp.ErrorCount++
		}
	}
	switch {
	case resp.Total == 0:
		resp.Code, resp.Msg = 400, "没有有效的目标"
		return
	case resp.PendingCount > 0:
		resp.Code, resp.Msg = 207, "部分记录待补齐"
	case resp.ErrorCount == resp.Total:
		resp.Code, resp.Msg = 422, "导入失败"
	case resp.ErrorCount > 0:
		resp.Code, resp.Msg = 207, "部分记录导入失败"
	case resp.SkipCount == resp.Total:
		resp.Msg = "所有记录均已存在"
	default:
		resp.Msg = "导入完成"
	}
	resp.Msg += fmt.Sprintf("，新增 %d 条，已存在 %d 条，失败 %d 条", resp.NewCount, resp.SkipCount, resp.ErrorCount)
	if resp.PendingCount+resp.RepairedCount > 0 {
		resp.Msg += fmt.Sprintf("，待补齐 %d 条，已补齐 %d 条。补齐仅针对原记录，保留原归属和地址关联", resp.PendingCount, resp.RepairedCount)
	}
}

// AssetSaveLogic 手动添加资产
type AssetSaveLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetSaveLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetSaveLogic {
	return &AssetSaveLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *AssetSaveLogic) AssetSave(req *types.AssetSaveReq) (resp *types.AssetSaveResp, err error) {
	host := strings.TrimSpace(req.Host)
	if host == "" {
		return nil, xerr.NewCodeErrorMsg(xerr.ParamError, "主机不能为空")
	}
	if req.Port <= 0 || req.Port > 65535 {
		return nil, xerr.NewCodeErrorMsg(xerr.ParamError, "端口范围 1-65535")
	}
	if !model.ValidAssetHost(host) {
		return nil, xerr.NewCodeErrorMsg(xerr.ParamError, "无效的主机名或IP")
	}

	var protocol, title string
	if req.Protocol != nil {
		protocol = strings.TrimSpace(strings.ToLower(*req.Protocol))
	}
	if req.Title != nil {
		title = strings.TrimSpace(*req.Title)
	}
	service := protocol
	isHTTP := protocol == "http" || protocol == "https"

	authority := host + ":" + strconv.Itoa(req.Port)

	asset := &model.Asset{
		Authority: authority,
		Host:      host,
		Port:      req.Port,
		Service:   service,
		IsHTTP:    isHTTP,
		Title:     title,
		Labels:    req.Labels,
	}
	if req.Memo != nil {
		asset.Memo = strings.TrimSpace(*req.Memo)
	}

	assetModel := l.svcCtx.GetAssetModel()
	historyModel := l.svcCtx.GetAssetHistoryModel()

	existing, err := assetModel.FindByAuthorityOnly(l.ctx, authority)
	if err != nil {
		return nil, xerr.NewServerError("无法核对已有资产")
	}
	if existing == nil {
		// Preserve exact legacy addresses on edit. New registrations use
		// the same unambiguous numeric addresses and DNS casing as imports.
		if model.InvalidInventoryAddress(host) {
			return nil, xerr.NewParamError("无效的数字地址，请填写完整的 IP 地址")
		}
		canonical := strings.ToLower(host)
		if addr, err := netip.ParseAddr(host); err == nil {
			canonical = addr.String()
		}
		if canonical != host {
			asset.Host = canonical
			asset.Authority = canonical + ":" + strconv.Itoa(req.Port)
			existing, err = assetModel.FindByAuthorityOnly(l.ctx, asset.Authority)
			if err != nil {
				return nil, xerr.NewServerError("无法核对已有资产")
			}
		}
	}
	finish := func(doc *model.Asset) error {
		if err := historyModel.EnsureManualHistory(l.ctx, doc); err != nil {
			return err
		}
		if err := assetModel.CompleteManual(l.ctx, doc); err != nil {
			return err
		}
		doc.PendingManual = nil
		return nil
	}
	if existing != nil {
		if existing.PendingManual != nil {
			if err := finish(existing); err != nil {
				invalidateAssetTargetCaches(l.svcCtx, "")
				l.Errorf("[AssetSave] previous save unconfirmed: %T", err)
				return nil, xerr.NewServerError("原变更历史或目标资料尚未确认，请核对记录")
			}
		}
		if existing.Host != "" {
			asset.Host = existing.Host
		}
		err = assetModel.EditInventoryRecord(l.ctx, existing, asset, req.Memo != nil)
	} else {
		// A partial edit must not recreate a missing record. New records still require the full form.
		if req.Title == nil || req.Protocol == nil || req.Labels == nil || req.Memo == nil {
			return nil, xerr.NewParamError("未找到原记录，新增时请提交完整表单")
		}
		err = assetModel.CreateInventoryRecord(l.ctx, asset)
		existing = asset
	}
	defer invalidateAssetTargetCaches(l.svcCtx, "")
	if err == mongo.ErrNoDocuments {
		return nil, xerr.NewCodeErrorMsg(409, "资产已变化或移除，请刷新后重试")
	}
	if err != nil {
		l.Errorf("[AssetSave] write unconfirmed: %T", err)
		return nil, xerr.NewServerError("无法确认保存结果，请刷新后核对")
	}
	if existing.PendingManual != nil {
		err = finish(existing)
	} else {
		// A no-op save can still repair missing legacy target metadata.
		err = upsertAssetTargetMeta(l.ctx, l.svcCtx.GetAssetTargetMetaModel(), asset.Host, existing.Domain, req.Labels)
	}
	if err != nil {
		l.Errorf("[AssetSave] save receipt unconfirmed: %T", err)
		return nil, xerr.NewServerError("修改已保存，但变更历史或目标资料尚未确认，请核对记录")
	}

	return &types.AssetSaveResp{Code: 0, Msg: "success"}, nil
}

// parseTarget 解析目标字符串，支持 IP:端口、URL、域名 格式
func parseTarget(target string) (host string, port int, scheme string, err error) {
	target = strings.TrimSpace(target)

	if target == "" {
		return "", 0, "", xerr.NewParamError("目标不能为空")
	}

	// 处理 URL 格式
	if strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://") {
		// 解析 URL
		if strings.HasPrefix(target, "https://") {
			scheme = "https"
			target = strings.TrimPrefix(target, "https://")
		} else {
			scheme = "http"
			target = strings.TrimPrefix(target, "http://")
		}

		// 去掉路径部分
		if idx := strings.Index(target, "/"); idx > 0 {
			target = target[:idx]
		}

		// 去掉查询参数
		if idx := strings.Index(target, "?"); idx > 0 {
			target = target[:idx]
		}

		if target == "" {
			return "", 0, "", fmt.Errorf("URL格式错误：缺少主机名")
		}

		// 解析 host:port
		if strings.Contains(target, ":") {
			parts := strings.SplitN(target, ":", 2)
			host = parts[0]
			if host == "" {
				return "", 0, "", fmt.Errorf("URL格式错误：主机名为空")
			}
			port, err = strconv.Atoi(parts[1])
			if err != nil {
				return "", 0, "", fmt.Errorf("端口格式错误：%s", parts[1])
			}
		} else {
			host = target
			if scheme == "https" {
				port = 443
			} else {
				port = 80
			}
		}
	} else if strings.Contains(target, ":") {
		// IP:端口 或 域名:端口 格式
		parts := strings.SplitN(target, ":", 2)
		host = parts[0]
		if host == "" {
			return "", 0, "", fmt.Errorf("格式错误：主机名为空")
		}
		port, err = strconv.Atoi(parts[1])
		if err != nil {
			return "", 0, "", fmt.Errorf("端口格式错误：%s", parts[1])
		}
		// 根据端口推断协议
		if port == 443 || port == 8443 {
			scheme = "https"
		} else {
			scheme = "http"
		}
	} else {
		// 只有 host（IP或域名），默认 80 端口
		host = target
		port = 80
		scheme = "http"
	}

	// 校验端口范围
	if port <= 0 || port > 65535 {
		return "", 0, "", fmt.Errorf("端口超出范围(1-65535)：%d", port)
	}

	// 手工登记只支持单个地址，完整、缩写的 IPv4 范围都不能当作域名入库。
	if first, last, ok := strings.Cut(host, "-"); ok {
		if address, err := netip.ParseAddr(first); err == nil && address.Is4() {
			_, suffixErr := strconv.ParseUint(last, 10, 8)
			if net.ParseIP(last) != nil || suffixErr == nil {
				return "", 0, "", fmt.Errorf("不支持地址范围，请逐行输入单个地址")
			}
		}
	}
	// 校验主机名格式（IP或域名）
	if !model.ValidAssetHost(host) {
		return "", 0, "", fmt.Errorf("无效的主机名或IP：%s", host)
	}

	return strings.ToLower(host), port, scheme, nil
}

// upsertAssetTargetMeta 将手动导入/添加的资产归并到顶层资产 meta 集合。
// 解析与 upsert 共用 model.AssetTargetMetaModel.EnsureForAsset，
// 与扫描结果保存（Worker 直连 MongoDB）保持一致，避免顶层资产列表只见手动新增。
//
// 子记录仅向顶层资产追加标签，不覆盖其他记录或用户设置的标签。
func upsertAssetTargetMeta(ctx context.Context, metaModel *model.AssetTargetMetaModel, host, domain string, labels []string) error {
	return metaModel.EnsureForAsset(ctx, host, domain, labels)
}
