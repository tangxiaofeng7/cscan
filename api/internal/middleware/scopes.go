package middleware

import (
	"strings"
	"sync"

	"cscan/internal/model"
)

// APIScope 标识一个 API 分组的访问权限，格式为 "<group>:<action>"
// 或 "*"（放行所有）。action ∈ {read, create, update, delete}。
type APIScope string

const (
	ScopeAll     APIScope = "*"
	ActionRead   string   = "read"
	ActionCreate string   = "create"
	ActionUpdate string   = "update"
	ActionDelete string   = "delete"
)

const (
	ScopeUser         APIScope = "user"
	ScopeAsset        APIScope = "asset"
	ScopeTask         APIScope = "task"
	ScopeVul          APIScope = "vul"
	ScopeWorker       APIScope = "worker"
	ScopeFingerprint  APIScope = "fingerprint"
	ScopePoc          APIScope = "poc"
	ScopeOnlineAPI    APIScope = "onlineapi"
	ScopeOrganization APIScope = "organization"
	ScopeDirscan      APIScope = "dirscan"
	ScopeSubdomain    APIScope = "subdomain"
	ScopeSubfinder    APIScope = "subfinder"
	ScopeNotify       APIScope = "notify"
	ScopeReport       APIScope = "report"
	ScopeAI           APIScope = "ai"
	ScopeContainer    APIScope = "container"
	ScopeJSFinder     APIScope = "jsfinder"
	ScopeBlacklist    APIScope = "blacklist"
	ScopeWeakpass     APIScope = "weakpass"
	ScopeReadonly     APIScope = "readonly"
)

// ScopeGroupMeta 描述一个分组的可读信息
type ScopeGroupMeta struct {
	Value       APIScope
	Label       string
	Description string
}

// ScopeGroups 返回所有分组（不含 "*"）的元信息
func ScopeGroups() []ScopeGroupMeta {
	return []ScopeGroupMeta{
		{ScopeUser, "用户资料", "个人资料、新手引导、账号列表与权限清单"},
		{"dashboard", "工作台", "概览、变化与资源使用情况"},
		{ScopeAsset, "资产", "端口、站点、域名、IP、截图与历史记录"},
		{"assets", "资产历史", "历史记录与版本对比"},
		{"cert", "证书", "证书列表与详情"},
		{ScopeTask, "任务", "任务详情、运行状态、模板与定时计划"},
		{ScopeVul, "漏洞", "漏洞列表、详情与统计"},
		{ScopeWorker, "扫描节点", "节点列表、运行配置与日志"},
		{ScopeFingerprint, "指纹", "指纹规则、分类与同步"},
		{"httpservice", "HTTP 服务", "服务映射与配置"},
		{ScopePoc, "POC", "自定义 POC、Nuclei 模板与标签映射"},
		{ScopeOnlineAPI, "在线搜索", "FOFA、Hunter、Quake API 聚合"},
		{ScopeOrganization, "组织", "组织信息与启用状态"},
		{ScopeDirscan, "目录扫描", "扫描字典与结果"},
		{ScopeSubdomain, "子域名字典", "子域名发现使用的词表"},
		{ScopeSubfinder, "Subfinder 配置", "子域名发现服务配置"},
		{ScopeNotify, "通知配置", "通知配置与高危过滤器"},
		{ScopeReport, "报告", "历史报告、定期报告与导出"},
		{ScopeAI, "AI 配置", "模型配置与辅助生成"},
		{ScopeContainer, "容器", "容器列表与历史日志"},
		{ScopeJSFinder, "JSFinder", "JavaScript 外链与发现配置"},
		{ScopeBlacklist, "黑名单", "黑名单规则配置"},
		{ScopeWeakpass, "弱口令字典", "字典文件、词条与统计"},
		{"role", "角色", "角色、菜单权限与菜单同步"},
		{"registration", "注册设置", "注册配置查询"},
		{"theme", "全局主题", "站点外观与主题"},
		{"branding", "品牌设置", "站点名称与标识"},
		{ScopeReadonly, "开放 API", "通过开放接口查询资产、漏洞和证书"},
	}
}

// Scope names describe what a permission enables. The wire values and the
// action combinations required by each registered route remain independent.
var permissionNames = map[APIScope]map[string]string{
	ScopeUser:         {ActionUpdate: "完成新手引导"},
	ScopeAsset:        {ActionCreate: "录入与导入资产", ActionUpdate: "编辑目标与标签", ActionDelete: "移除资产与标签"},
	ScopeTask:         {ActionCreate: "提交与运行任务", ActionUpdate: "编辑任务与调度", ActionDelete: "停止、归档与移除任务"},
	ScopeVul:          {ActionCreate: "复核漏洞", ActionUpdate: "设置漏洞状态", ActionDelete: "清理漏洞记录"},
	ScopeWorker:       {ActionUpdate: "配置与重启节点", ActionDelete: "清空节点日志"},
	ScopeFingerprint:  {ActionCreate: "维护与同步指纹", ActionUpdate: "设置指纹状态", ActionDelete: "清理指纹与停止批次"},
	"httpservice":     {ActionCreate: "保存与导入映射", ActionUpdate: "配置 HTTP 服务", ActionDelete: "移除服务映射"},
	ScopePoc:          {ActionCreate: "维护与验证 POC", ActionUpdate: "设置模板状态", ActionDelete: "清理 POC 与模板"},
	ScopeOnlineAPI:    {ActionRead: "搜索在线数据", ActionCreate: "配置数据源与导入结果"},
	ScopeOrganization: {ActionCreate: "创建与保存组织", ActionUpdate: "启用或停用组织", ActionDelete: "移除组织"},
	ScopeDirscan:      {ActionCreate: "使用与保存目录字典", ActionUpdate: "清空目录数据", ActionDelete: "移除目录字典与结果"},
	ScopeSubdomain:    {ActionCreate: "使用与保存子域名字典", ActionUpdate: "清空子域名字典", ActionDelete: "移除子域名字典"},
	ScopeSubfinder:    {ActionCreate: "配置发现服务"},
	ScopeNotify:       {ActionCreate: "配置与测试通知", ActionDelete: "移除通知配置"},
	ScopeReport:       {ActionCreate: "生成定期报告"},
	ScopeAI:           {ActionCreate: "配置模型与生成 POC"},
	ScopeJSFinder:     {ActionCreate: "配置外链发现", ActionUpdate: "重置外链配置", ActionDelete: "清理外链记录"},
	ScopeBlacklist:    {ActionCreate: "配置黑名单规则"},
	ScopeWeakpass:     {ActionCreate: "使用与导入弱口令字典", ActionUpdate: "清空弱口令字典", ActionDelete: "移除弱口令字典"},
	"role":            {ActionCreate: "同步角色菜单"},
	"theme":           {ActionCreate: "设置全局主题"},
	"branding":        {ActionCreate: "设置站点品牌"},
	ScopeReadonly:     {ActionRead: "查询开放 API"},
}

func (g ScopeGroupMeta) PermissionLabel(action string) string {
	if name := permissionNames[g.Value][action]; name != "" {
		return name
	}
	if action == ActionRead {
		return "查看" + g.Label
	}
	return g.Label
}

// ScopeActions 返回所有 CRUD 动作标识
func ScopeActions() []string {
	return []string{ActionRead, ActionCreate, ActionUpdate, ActionDelete}
}

// ScopeMeta 兼容旧引用：以单条 scope 描述形式返回所有 <group>:<action> 组合
// （前端切换为新的分组矩阵结构后此用法已废弃，但保留以避免破坏外部调用）
type ScopeMeta struct {
	Value       APIScope
	Label       string
	Description string
}

// ValidScope 判断新签发的 scope 是否对应已注册的权限，不影响历史令牌的鉴权。
//   - "*" 全量放行
//   - "<group>"         匹配整个分组（视为该分组全部动作放行；向后兼容）
//   - "<group>:<action>" 匹配分组下的具体动作
func ValidScope(s string) bool {
	if s == string(ScopeAll) {
		return true
	}
	group, action := splitScope(s)
	if action == "" {
		// 纯分组：校验是否为已知分组
		return s == group && knownGroup(group)
	}
	return knownAction(action) && registeredScopes()[s]
}

var registeredScopes = sync.OnceValue(func() map[string]bool {
	valid := make(map[string]bool)
	for group, routes := range TokenScopeRoutes(&model.Role{Name: model.RoleSuperadmin}) {
		for _, route := range routes {
			for _, action := range route.Actions {
				valid[string(group)+":"+action] = true
			}
		}
	}
	return valid
})

func knownGroup(g string) bool {
	for _, m := range ScopeGroups() {
		if string(m.Value) == g {
			return true
		}
	}
	return false
}

func knownAction(a string) bool {
	for _, x := range ScopeActions() {
		if x == a {
			return true
		}
	}
	return false
}

// splitScope 拆分 "<group>:<action>"，无 ":" 时返回 (group, "")
func splitScope(s string) (group, action string) {
	if idx := strings.Index(s, ":"); idx >= 0 {
		return s[:idx], s[idx+1:]
	}
	return s, ""
}

// RouteToScope 将 /api/v1/<group>/... 路径映射到 "<group>:<action>"
// 路径不含 /api/v1 前缀或第三段为空时返回 "*"；
// 末段动词未能识别为 CRUD 时默认归为 read。
func RouteToScope(path string) APIScope {
	const prefix = "/api/v1/"
	const openPrefix = "/api/open/v1/"
	// 开放 API 统一映射到 readonly:read，用于校验 PAT 的授权范围。
	if strings.HasPrefix(path, openPrefix) {
		return APIScope(string(ScopeReadonly) + ":" + ActionRead)
	}
	if !strings.HasPrefix(path, prefix) {
		return ScopeAll
	}
	rest := strings.TrimPrefix(path, prefix)
	if rest == "" {
		return ScopeAll
	}
	// 取第一段作 group
	idx := strings.Index(rest, "/")
	group := rest
	tail := ""
	if idx >= 0 {
		group = rest[:idx]
		tail = rest[idx+1:]
	}
	if group == "" {
		return ScopeAll
	}
	if group == string(ScopeTask) && (tail == "archive" || tail == "restore") {
		return APIScope(group + ":" + ActionDelete)
	}
	return APIScope(group + ":" + actionOfPath(tail))
}

// actionOfPath 由末尾若干段推断 CRUD 动作：
//   - create/save/import/upload/add/enable/sync/run/use/validate/start/recovery/generate/runNow → create
//   - update/edit/set/rename/move/reset/disable/refresh/restart/control/pause/resume/clear     → update
//   - delete/remove/revoke/stop                                                                  → delete
//   - 其它（list/get/stat/detail/info/find/export/batch*/sync 等）                              → read
//
// 当末段本身不是动词（如 "labels"）时，回退扫描整段路径中的动词前缀，
// 让 "updateLabels"、"updateEnabled"、"updateStatus"、"generatePoc" 也能被识别。
func actionOfPath(tail string) string {
	if tail == "" {
		return ActionRead
	}
	segs := strings.Split(tail, "/")
	last := strings.ToLower(segs[len(segs)-1])
	if last == "" {
		return ActionRead
	}
	if a, ok := verbOf(last); ok {
		return a
	}
	if strings.HasPrefix(last, "batch") {
		if strings.Contains(last, "delete") || strings.Contains(last, "remove") {
			return ActionDelete
		}
		if strings.Contains(last, "update") || strings.Contains(last, "edit") || strings.Contains(last, "set") {
			return ActionUpdate
		}
		return ActionRead
	}
	// 末段不是动词：回退扫描每段是否以动词开头（updateLabels → update）
	for i := len(segs) - 1; i >= 0; i-- {
		seg := strings.ToLower(segs[i])
		if a, ok := verbStartWith(seg); ok {
			return a
		}
	}
	return ActionRead
}

// verbOf 判断整段是否为一个完整动词
func verbOf(seg string) (string, bool) {
	switch seg {
	case "create", "save", "import", "upload", "add", "enable", "sync", "run", "use", "validate", "start", "recovery", "importall", "runnow", "generate", "test", "retry":
		return ActionCreate, true
	case "update", "edit", "set", "rename", "move", "clear", "reset", "disable", "refresh", "restart", "control", "pause", "resume":
		return ActionUpdate, true
	case "delete", "remove", "revoke", "stop":
		return ActionDelete, true
	}
	return "", false
}

// verbStartWith 判断段是否以动词前缀开头（updateLabels → update）
func verbStartWith(seg string) (string, bool) {
	prefixes := []struct {
		prefix string
		act    string
	}{
		{"create", ActionCreate},
		{"save", ActionCreate},
		{"import", ActionCreate},
		{"upload", ActionCreate},
		{"add", ActionCreate},
		{"enable", ActionCreate},
		{"sync", ActionCreate},
		{"run", ActionCreate},
		{"use", ActionCreate},
		{"validate", ActionCreate},
		{"start", ActionCreate},
		{"generate", ActionCreate},
		{"test", ActionCreate},
		{"update", ActionUpdate},
		{"edit", ActionUpdate},
		{"set", ActionUpdate},
		{"rename", ActionUpdate},
		{"move", ActionUpdate},
		{"reset", ActionUpdate},
		{"disable", ActionUpdate},
		{"refresh", ActionUpdate},
		{"restart", ActionUpdate},
		{"control", ActionUpdate},
		{"pause", ActionUpdate},
		{"resume", ActionUpdate},
		{"clear", ActionUpdate},
		{"delete", ActionDelete},
		{"remove", ActionDelete},
		{"revoke", ActionDelete},
		{"stop", ActionDelete},
	}
	for _, p := range prefixes {
		if strings.HasPrefix(seg, p.prefix) {
			return p.act, true
		}
	}
	return "", false
}

// ScopeAllowed 检查 PAT scopes 是否放行某路由。
// 规则：
//   - scopes 为 nil/空 → 放行（防御性：旧 Token 未配置 scope 时保持兼容）
//   - scopes 含 "*" → 放行所有
//   - 否则按路由推导 "<group>:<action>"，必须在 scopes 集合内。
//   - 若 PAT 持有的是纯分组（无 action），视为该分组下全部动作放行。
func ScopeAllowed(scopes []string, path string) bool {
	return grantsScope(scopes, RouteToScope(path))
}

// A registered action can narrow the legacy path-based scope, never expand it.
// Unknown actions and browser-only operations fail closed even with "*".
func registeredScopeAllowed(scopes []string, path, action string) bool {
	if !knownAction(action) {
		return false
	}
	legacy := RouteToScope(path)
	group, _ := splitScope(string(legacy))
	return legacy != ScopeAll && grantsScope(scopes, legacy) &&
		grantsScope(scopes, APIScope(group+":"+action))
}

func grantsScope(scopes []string, need APIScope) bool {
	if len(scopes) == 0 {
		return true
	}
	group, _ := splitScope(string(need))
	for _, s := range scopes {
		if s == string(ScopeAll) || s == string(need) || s == group {
			return true
		}
	}
	return false
}
