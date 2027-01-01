package middleware

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// The registered method and path determine both menu grants and the extra
// PAT action. The original scope check in Handle remains mandatory.
const sessionOnly = "session"

const inventoryReadKey ContextKey = "inventoryRegistrationRead"
const resourceNamesKey ContextKey = "dashboardResourceNames"
const cronAccessKey ContextKey = "cronRecordAccess"
const spacePlanMenu = "/space-engine/cron-task"

// 共享路由通过后，仍需按已授权的菜单限制记录类型。表单权限只适用于详情。
type CronAccess struct {
	Scan, Space bool
}

func CurrentCronAccess(ctx context.Context) CronAccess {
	access, _ := ctx.Value(cronAccessKey).(CronAccess)
	return access
}

func (a CronAccess) Allows(kind string) bool {
	switch model.CronTaskType(kind) {
	case model.CronTaskTypeScan:
		return a.Scan
	case model.CronTaskTypeSpaceEngine:
		return a.Space
	default:
		return false
	}
}

func CanReadResourceNames(ctx context.Context) bool {
	allowed, _ := ctx.Value(resourceNamesKey).(bool)
	return allowed
}

// CanReadInventoryRegistration distinguishes inventory readers from users who
// only have access to a task form on the two shared routes.
func CanReadInventoryRegistration(ctx context.Context) bool {
	allowed, _ := ctx.Value(inventoryReadKey).(bool)
	return allowed
}

type consoleRule struct {
	patAction string
	self      bool
	admin     bool
	menus     []string
}

type ConsoleRoleLookup func(context.Context, string) (*model.Role, error)

var consoleRules = buildConsoleRules()

func buildConsoleRules() map[string]consoleRule {
	rules := make(map[string]consoleRule)
	add := func(method string, rule consoleRule, paths string) {
		for _, path := range strings.Fields(paths) {
			key := method + " /api/v1/" + path
			if _, duplicate := rules[key]; duplicate {
				panic("duplicate access policy: " + key)
			}
			rules[key] = rule
		}
	}
	post := func(action, menus, paths string) {
		add(http.MethodPost, consoleRule{patAction: action, menus: strings.Fields(menus)}, paths)
	}
	manage := func(action, menus, paths string) {
		add(http.MethodPost, consoleRule{patAction: action, admin: true, menus: strings.Fields(menus)}, paths)
	}
	const inventory = "/asset-management/space-search"
	const forms = model.MenuTaskCreate + " /task/edit/:id " + model.MenuCronTaskCreate + " /cron-task/edit/:id"
	const plans = model.MenuCronTask + " " + spacePlanMenu
	const planForms = model.MenuCronTaskCreate + " /cron-task/edit/:id " + spacePlanMenu
	const settings = "/space-engine/api-config"
	const taskControl = model.MenuTask + " /task/detail"

	// Self-service routes get the same PAT check as managed routes. A PAT
	// cannot issue or reactivate another credential or change an identity.
	add(http.MethodPost, consoleRule{self: true, patAction: ActionRead},
		"user/profile/get user/token/scopes user/onboarding/status role/menus/sync")
	add(http.MethodPost, consoleRule{self: true, patAction: ActionUpdate}, "user/onboarding/complete")
	add(http.MethodPost, consoleRule{self: true, patAction: sessionOnly}, `
        user/profile/update user/avatar/upload user/avatar/update user/password/change
        user/token/create user/token/preview user/token/issue user/token/list user/token/setStatus user/scanConfig/get user/scanConfig/save`)

	post(ActionRead, "/dashboard", "dashboard/changes dashboard/summary dashboard/resources")
	post(ActionRead, "/organization /settings-mcp "+inventory+" "+forms+" "+plans+" "+model.MenuTask, "organization/list")
	post(ActionRead, inventory, `
        asset/list asset/port/list asset/stat asset/groups asset/inventory asset/screenshots asset/filterOptions
        asset/detail asset/exposures asset/target/detail asset/target/assets asset/media asset/target/groups
        asset/target/certs asset/history asset/diff/list asset/diff/stat asset/app/list asset/app/stat
        asset/icon/list asset/icon/stat asset/site/list asset/site/stat asset/domain/list asset/domain/stat
        asset/ip/list asset/ip/stat asset/fingerprints/list asset/ports/stats assets/withScans assets/dirscans
        assets/vulnscans assets/history assets/compareVersions vul/list vul/detail vul/stat
        dirscan/result/list dirscan/result/stat dirscan/result/detail jsfinder/list jsfinder/detail cert/list cert/detail`)
	post(ActionRead, inventory+" "+forms, "asset/target/list asset/target/registrationAdvice")
	manage(sessionOnly, inventory, "asset/target/registration/history")
	// The shared inventory has no per-row owner ACL. Requiring an administrator
	// for shared writes also rejects a mixed batch before it can partially run.
	manage(ActionDelete, inventory, `
        asset/groups/delete asset/target/delete/review asset/removeLabel asset/delete asset/batchDelete
        asset/app/batchDelete asset/icon/batchDelete asset/site/delete asset/site/batchDelete asset/domain/delete
        asset/domain/batchDelete asset/ip/delete asset/ip/batchDelete vul/delete vul/batchDelete vul/clear/review
        dirscan/result/delete dirscan/result/batchDelete dirscan/result/clear/review jsfinder/clear/review`)
	manage(ActionUpdate, inventory, "asset/target/update asset/updateLabels vul/updateStatus")
	manage(ActionCreate, inventory, "asset/target/rediscover asset/addLabel asset/import asset/save vul/reverify")

	post(ActionRead, model.MenuTask, "task/list task/stat")
	post(ActionRead, taskControl+" /task/edit/:id /report", "task/detail")
	post(ActionRead, taskControl, "task/logs task/chunk/progress")
	post(ActionRead, model.MenuTaskCreate, "task/chunk/preview")
	post(ActionCreate, model.MenuTaskCreate, "task/create task/quickCreate")
	post(ActionUpdate, "/task/edit/:id", "task/update")
	manage(ActionDelete, taskControl, "task/delete task/batchDelete task/archive task/restore task/stop")
	manage(ActionUpdate, taskControl, "task/pause task/resume")
	manage(ActionCreate, taskControl, "task/retry task/start")
	post(ActionRead, model.MenuScanTemplate+" "+forms, "task/profile/list task/template/list task/template/detail task/template/categories")
	post(ActionCreate, model.MenuScanTemplate+" "+forms, "task/template/use")
	post(ActionRead, model.MenuScanTemplate, "task/template/export")
	manage(ActionCreate, model.MenuScanTemplate, "task/profile/save task/template/save task/template/fromTask task/template/import")
	manage(ActionDelete, model.MenuScanTemplate, "task/profile/delete task/template/delete")
	post(ActionRead, plans, "task/cron/list")
	post(ActionRead, model.MenuCronTask+" "+planForms, "task/cron/detail")
	post(ActionCreate, planForms, "task/cron/validate")
	post(ActionCreate, model.MenuCronTaskCreate+" /space-engine/cron-task", "task/cron/save task/cron/create")
	post(ActionUpdate, "/cron-task/edit/:id", "task/cron/update")
	post(ActionUpdate, "/space-engine/cron-task", "task/cron/space/update")
	manage(ActionUpdate, plans, "task/cron/rename task/cron/toggle")
	manage(ActionDelete, plans, "task/cron/delete task/cron/batchDelete")
	manage(ActionCreate, plans, "task/cron/runNow")
	post(ActionRead, "/report", "report/history report/cert-alerts report/detail report/export report/periodic/export")
	post(ActionCreate, "/report", "report/periodic/generate")

	post(ActionRead, "/space-engine/online-search", "onlineapi/search onlineapi/import/progress onlineapi/import/result")
	manage(ActionCreate, "/space-engine/online-search", "onlineapi/import onlineapi/importAll")
	post(ActionRead, settings+" /space-engine/online-search /space-engine/cron-task", "onlineapi/config/list")
	manage(ActionCreate, settings, "onlineapi/config/save")
	post(ActionRead, "/poc "+forms, `
        poc/tagmapping/list poc/custom/list poc/custom/categories poc/nuclei/templates poc/nuclei/categories
        dirscan/dict/list dirscan/dict/enabled subdomain/dict/list subdomain/dict/enabled
        weakpass/dict/list weakpass/dict/enabled weakpass/dict/stats`)
	post(ActionRead, "/poc", "poc/nuclei/detail poc/detail poc/queryResult")
	// The export dumps whole credential dictionaries; restrict it to administrators and
	// let the admin decision log serve as the audit record.
	manage(ActionRead, "/poc", "weakpass/dict/export")
	manage(ActionCreate, "/poc", `
        poc/tagmapping/save poc/custom/save poc/custom/batchImport poc/custom/scanAssets poc/nuclei/sync
        poc/custom/validate poc/custom/validateSyntax poc/batchValidate ai/generatePoc
        dirscan/dict/save subdomain/dict/save weakpass/dict/save weakpass/dict/import weakpass/dict/parse`)
	manage(ActionUpdate, "/poc", "poc/nuclei/updateEnabled")
	manage(ActionDelete, "/poc", `
        poc/tagmapping/delete poc/custom/delete poc/custom/clearAll poc/nuclei/clear
        dirscan/dict/delete dirscan/dict/clear subdomain/dict/delete subdomain/dict/clear
        weakpass/dict/delete weakpass/dict/clear`)
	post(ActionRead, "/fingerprint "+forms, "fingerprint/list fingerprint/categories fingerprint/active/list")
	post(ActionRead, "/fingerprint", "fingerprint/httpservice/list fingerprint/active/export httpservice/mapping/list httpservice/export")
	add(http.MethodGet, consoleRule{patAction: ActionRead, menus: []string{"/fingerprint"}}, "httpservice/config")
	manage(ActionCreate, "/fingerprint", `
        fingerprint/save fingerprint/sync fingerprint/import fingerprint/importFromFile
        fingerprint/validate fingerprint/batchValidate fingerprint/matchAssets fingerprint/httpservice/save
        fingerprint/active/save fingerprint/active/import fingerprint/active/validate httpservice/mapping/save httpservice/import`)
	manage(ActionUpdate, "/fingerprint", "fingerprint/updateEnabled fingerprint/batchUpdateEnabled httpservice/config")
	manage(ActionRead, "/fingerprint", "fingerprint/batchProgress fingerprint/batchResult")
	manage(ActionDelete, "/fingerprint", `
        fingerprint/delete fingerprint/clearCustom fingerprint/batchStop fingerprint/httpservice/delete
        fingerprint/active/delete fingerprint/active/clear httpservice/mapping/delete`)
	post(ActionRead, "/settings-subfinder", "subfinder/provider/list subfinder/provider/info")
	manage(ActionCreate, "/settings-subfinder", "subfinder/provider/save")
	manage(ActionRead, "/settings-notify", "notify/config/list notify/providers")
	manage(ActionCreate, "/settings-notify", "notify/config/test notify/config/save")
	manage(ActionDelete, "/settings-notify", "notify/config/delete")
	manage(sessionOnly, "/proxy-pool", `proxy/config/get proxy/config/save proxy/config/history proxy/import
		proxy/status/get proxy/status/check proxy/pool/request-logs`)
	post(ActionRead, "/high-risk-filter", "notify/highrisk/config/get")
	manage(ActionCreate, "/high-risk-filter", "notify/highrisk/config/save")
	post(ActionRead, "/blacklist", "blacklist/config/get")
	manage(ActionCreate, "/blacklist", "blacklist/config/save blacklist/save")
	post(ActionRead, inventory+" "+forms, "jsfinder/config/get")
	manage(ActionCreate, inventory, "jsfinder/config/save")
	manage(ActionUpdate, inventory, "jsfinder/config/reset")
	// Shared theme settings live in the header, without a dedicated menu.
	manage(ActionCreate, "", "theme/config/save")
	manage(ActionCreate, "/settings-branding", "branding/config/save")
	manage(ActionRead, "/settings-role /user", "role/list")
	manage(ActionRead, "/settings-role", "role/detail role/menus/options")
	manage(sessionOnly, "/settings-role", "role/create role/update role/delete")
	manage(sessionOnly, "/settings-mcp", "mcp/config/get mcp/config/save mcp/clients mcp/scope/list mcp/client/create mcp/client/scope mcp/client/status mcp/audit/list")
	manage(sessionOnly, "/settings-mcp", "mcp/services mcp/service/change")
	manage(ActionRead, "/user", "user/list")
	manage(sessionOnly, "/user", "user/resetPassword user/create user/update user/delete user/approve")
	manage(ActionRead, "/registration-config", "registration/config/get")
	manage(sessionOnly, "/registration-config", "registration/config/save")
	manage(ActionRead, "/worker "+forms+" /worker-logs /task", "worker/list")
	manage(ActionUpdate, "/worker", "worker/rename worker/concurrency worker/restart")
	manage(sessionOnly, "/worker", "worker/install/command worker/install/refresh")
	manage(ActionRead, "/worker-logs", "worker/logs/history worker/logs/export container/list container/logs/fetch")
	manage(ActionDelete, "/worker-logs", "worker/logs/clear")
	add(http.MethodGet, consoleRule{patAction: ActionRead, admin: true, menus: []string{"/worker-logs"}}, "container/logs/dates container/logs/files container/logs/history")
	manage(ActionRead, "/ai-config", "ai/config/get")
	manage(ActionCreate, "/ai-config", "ai/config/save")
	manage(sessionOnly, "/ai-config", "ai/config/models ai/config/test")
	manage(sessionOnly, "/organization", "organization/ownership")
	manage(ActionCreate, "/organization", "organization/save organization/create")
	manage(ActionDelete, "/organization", "organization/delete")
	manage(ActionUpdate, "/organization", "organization/updateStatus")
	for _, resource := range []string{"assets", "vulns", "certs"} {
		for _, suffix := range []string{"", "/:id"} {
			rules["GET /api/open/v1/"+resource+suffix] = consoleRule{patAction: ActionRead, menus: []string{inventory}}
		}
	}
	return rules
}

func (rule consoleRule) permits(role *model.Role) bool {
	if role == nil || role.Name == "" {
		return false
	}
	if role.Name == model.RoleSuperadmin {
		return true
	}
	if rule.admin && role.Name != model.RoleAdmin && !role.IsSuperadmin {
		return false
	}
	if len(rule.menus) == 0 {
		return rule.admin
	}
	for _, path := range rule.menus {
		if slices.Contains(role.MenuPaths, path) {
			return true
		}
	}
	return false
}

// Only opt in handlers which constrain every result (including counts and
// facets) by an authoritative organization ID. New routes default to denied.
func orgBoundRoute(key string) bool {
	switch key {
	case "POST /api/v1/organization/list",
		"POST /api/v1/task/list", "POST /api/v1/task/detail",
		"POST /api/v1/asset/list", "POST /api/v1/asset/detail",
		"GET /api/open/v1/assets", "GET /api/open/v1/assets/:id":
		return true
	}
	return false
}

// TokenScopeRoutes describes the same two checks as registeredScopeAllowed.
// A route can require both its legacy action and a stricter registered action.
func TokenScopeRoutes(role *model.Role) map[APIScope][]types.UserTokenScopeRoute {
	groups := make(map[APIScope][]types.UserTokenScopeRoute)
	for key, rule := range consoleRules {
		if !knownAction(rule.patAction) || (!rule.self && !rule.permits(role)) {
			continue
		}
		method, path, _ := strings.Cut(key, " ")
		group, legacy := splitScope(string(RouteToScope(path)))
		actions := []string{rule.patAction}
		if legacy != rule.patAction {
			actions = append(actions, legacy)
		}
		scope := APIScope(group)
		groups[scope] = append(groups[scope], types.UserTokenScopeRoute{
			Method: method, Path: path, Actions: actions,
			OrgBound: orgBoundRoute(key) && consoleRules["POST /api/v1/organization/list"].permits(role),
		})
	}
	for _, routes := range groups {
		slices.SortFunc(routes, func(a, b types.UserTokenScopeRoute) int {
			return cmp.Or(cmp.Compare(a.Path, b.Path), cmp.Compare(a.Method, b.Method))
		})
	}
	return groups
}

// ConsoleAccess runs after authentication. Shared writes use current role
// grants, including for PATs and for roles changed by another API instance.
func ConsoleAccess(method, path string, lookup ConsoleRoleLookup, adminOnly bool, next http.HandlerFunc) http.HandlerFunc {
	rule, known := consoleRules[method+" "+path]
	rule.admin = rule.admin || adminOnly
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		user, name := GetUserId(ctx), GetRole(ctx)
		if !known || user == "" || name == "" {
			forbidden(w, "无权访问该功能")
			return
		}
		if GetTokenId(ctx) != "" {
			if grant := TokenGrant(ctx); grant != nil {
				key := method + " " + path
				if !orgBoundRoute(key) || !slices.Contains(grant.Routes, key) {
					forbidden(w, "该接口不在令牌的组织授权范围内")
					return
				}
			}
			scopes, ok := ctx.Value(patScopesKey).([]string)
			if !ok || !registeredScopeAllowed(scopes, path, rule.patAction) {
				forbidden(w, "Token不允许执行此操作")
				return
			}
		}
		if rule.self && !rule.admin {
			next(w, r)
			return
		}
		role, err := lookup(ctx, name)
		if err != nil {
			logx.WithContext(ctx).Errorf("读取角色权限失败 %T", err)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":503,"msg":"暂时无法确认权限，请重试"}`))
			return
		}
		allowed := role != nil && role.Name == name && rule.permits(role)
		if TokenGrant(ctx) != nil {
			allowed = allowed && consoleRules["POST /api/v1/organization/list"].permits(role)
		}
		if rule.admin {
			logx.WithContext(ctx).Infof("管理权限判定 user=%s method=%s route=%s allowed=%t", user, method, path, allowed)
		}
		if !allowed {
			forbidden(w, "无权访问该功能")
			return
		}
		switch path {
		case "/api/v1/task/cron/list", "/api/v1/task/cron/detail",
			"/api/v1/task/cron/delete", "/api/v1/task/cron/batchDelete":
			all := name == model.RoleSuperadmin
			access := CronAccess{
				Scan:  all || slices.Contains(role.MenuPaths, model.MenuCronTask),
				Space: all || slices.Contains(role.MenuPaths, spacePlanMenu),
			}
			if path == "/api/v1/task/cron/detail" {
				access.Scan = access.Scan || slices.Contains(role.MenuPaths, model.MenuCronTaskCreate) ||
					slices.Contains(role.MenuPaths, "/cron-task/edit/:id")
			}
			r = r.WithContext(context.WithValue(ctx, cronAccessKey, access))
		}
		if path == "/api/v1/asset/target/list" || path == "/api/v1/asset/target/registrationAdvice" {
			inventory := consoleRules["POST /api/v1/asset/target/detail"]
			r = r.WithContext(context.WithValue(ctx, inventoryReadKey, inventory.permits(role)))
		}
		if path == "/api/v1/dashboard/resources" || path == "/api/v1/task/chunk/progress" {
			const workerList = "/api/v1/worker/list"
			workers := consoleRules["POST "+workerList]
			scopes, _ := ctx.Value(patScopesKey).([]string)
			showNames := workers.permits(role) && (GetTokenId(ctx) == "" || registeredScopeAllowed(scopes, workerList, workers.patAction))
			r = r.WithContext(context.WithValue(ctx, resourceNamesKey, showNames))
		}
		next(w, r)
	}
}
