//go:build localconsole

package handler

import (
	"context"
	"net/http"

	"cscan/api/internal/handler/ai"
	"cscan/api/internal/handler/asset"
	"cscan/api/internal/handler/blacklist"
	"cscan/api/internal/handler/dirscan"
	"cscan/api/internal/handler/fingerprint"
	"cscan/api/internal/handler/jsfinder"
	"cscan/api/internal/handler/notify"
	"cscan/api/internal/handler/onlineapi"
	"cscan/api/internal/handler/organization"
	"cscan/api/internal/handler/poc"
	"cscan/api/internal/handler/report"
	"cscan/api/internal/handler/role"
	"cscan/api/internal/handler/subfinder"
	"cscan/api/internal/handler/task"
	"cscan/api/internal/handler/user"
	"cscan/api/internal/handler/vul"
	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"github.com/zeromicro/go-zero/rest/httpx"
)

// LocalConsoleReads is an explicit set of display endpoints. No external
// connectors, execution handlers, schedulers or production lifecycle hooks.
func LocalConsoleReads(s *svc.ServiceContext) map[string]http.HandlerFunc {
	db := s.MongoDB
	s.OrganizationModel = model.NewOrganizationModel(db)
	s.CronTaskModel = model.NewCronTaskModel(db)
	s.ScanTemplateModel = model.NewScanTemplateModel(db)
	s.FingerprintModel = model.NewFingerprintModel(db)
	s.ActiveFingerprintModel = model.NewActiveFingerprintModel(db)
	s.NucleiTemplateModel = model.NewNucleiTemplateModel(db)
	s.CustomPocModel = model.NewCustomPocModel(db)
	s.TagMappingModel = model.NewTagMappingModel(db)
	s.HttpServiceMappingModel = model.NewHttpServiceMappingModel(db)
	s.NotifyConfigModel = model.NewNotifyConfigModel(db)
	s.TemplateCategories = []string{}
	s.TemplateTags = []string{}
	s.TemplateStats = map[string]int{}
	s.LogCollector = svc.LocalLogDirectory()
	return map[string]http.HandlerFunc{
		"user/list":          user.UserListHandler(s),
		"organization/list":  organization.OrganizationListHandler(s),
		"role/list":          role.RoleListHandler(s),
		"role/menus/options": role.RoleMenuOptionsHandler(s),
		"report/history":     report.ReportHistoryHandler(s),
		"mcp/config/get":     mcpAdmin(s, localServiceStatus),
		"mcp/clients":        mcpAdmin(s, logic.ListMCPClients),
		"mcp/scope/list":     mcpAdmin(s, listMCPScopes),
		"mcp/audit/list":     mcpAdmin(s, listMCPAudit),
		"worker/list": func(w http.ResponseWriter, r *http.Request) {
			data, err := logic.NewWorkerListLogic(r.Context(), s).StoredWorkerList()
			if err != nil {
				http.Error(w, "status unavailable", 503)
				return
			}
			httpx.OkJson(w, data)
		},
		"asset/target/list":            asset.AssetTargetListHandler(s),
		"asset/inventory":              asset.AssetInventoryHandler(s),
		"asset/stat":                   asset.AssetStatHandler(s),
		"asset/filterOptions":          asset.AssetFilterOptionsHandler(s),
		"asset/fingerprints/list":      asset.AssetFingerprintsListHandler(s),
		"asset/ports/stats":            asset.AssetPortsStatsHandler(s),
		"vul/list":                     vul.VulListHandler(s),
		"vul/stat":                     vul.VulStatHandler(s),
		"dirscan/result/list":          dirscan.DirScanListHandlerV2(s),
		"dirscan/result/stat":          dirscan.DirScanResultStatHandler(s),
		"jsfinder/list":                jsfinder.JSFinderListHandler(s),
		"task/list":                    task.MainTaskListHandler(s),
		"task/cron/list":               task.CronTaskListHandler(s),
		"task/template/list":           task.ScanTemplateListHandler(s),
		"onlineapi/config/list":        onlineapi.APIConfigListHandler(s),
		"subfinder/provider/info":      subfinder.SubfinderProviderInfoHandler(s),
		"subfinder/provider/list":      subfinder.SubfinderProviderListHandler(s),
		"ai/config/get":                ai.AIConfigGetHandler(s),
		"user/scanConfig/get":          user.GetScanConfigHandler(s),
		"proxy/config/get":             notify.ProxyConfigGetHandler(s),
		"blacklist/config/get":         blacklist.BlacklistConfigGetHandler(s),
		"notify/config/list":           notify.NotifyConfigListHandler(s),
		"notify/providers":             notify.NotifyProviderListHandler(s),
		"notify/highrisk/config/get":   notify.HighRiskFilterConfigGetHandler(s),
		"fingerprint/list":             fingerprint.FingerprintListHandler(s),
		"fingerprint/categories":       fingerprint.FingerprintCategoriesHandler(s),
		"fingerprint/httpservice/list": fingerprint.HttpServiceMappingListHandler(s),
		"fingerprint/active/list":      fingerprint.ActiveFingerprintListHandler(s),
		"poc/nuclei/categories":        poc.NucleiTemplateCategoriesHandler(s),
		"poc/nuclei/templates":         poc.NucleiTemplateListHandler(s),
		"poc/custom/categories":        poc.CustomPocCategoriesHandler(s),
		"poc/custom/list":              poc.CustomPocListHandler(s),
		"poc/tagmapping/list":          poc.TagMappingListHandler(s),
	}
}

// This build never mounts the MCP service. The normal installation's defaults
// would incorrectly show it as enabled when no configuration has been written.
func localServiceStatus(context.Context, *svc.ServiceContext, *model.User, struct{}) (configResponse, error) {
	return configResponse{
		BaseResp: types.BaseResp{Code: 0, Msg: "success"}, Config: &model.MCPConfig{AllowedTools: []string{}},
		Tools: model.MCPTools(), ToolGroups: model.MCPToolGroups(), GrantableTools: []string{}, OrgLimit: model.MaxMCPOrgs,
	}, nil
}
