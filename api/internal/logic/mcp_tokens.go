package logic

import (
	"slices"
	"strings"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

type MCPTokenPreview struct {
	types.BaseResp
	PlatformSummary bool                      `json:"platformSummary,omitempty"`
	Revision        int64                     `json:"revision"`
	MCPTools        []string                  `json:"mcpTools"`
	Organizations   []model.GrantOrganization `json:"organizations"`
}

// Profile routes are also used by regular users. Re-check the same live
// session and menu as the provider console before reading delegated grants.
func (l *UserProfileLogic) mcpIssuer() (*model.User, error) {
	id, err := primitive.ObjectIDFromHex(middleware.GetUserId(l.ctx))
	if err != nil || id.IsZero() || middleware.GetTokenId(l.ctx) != "" {
		return nil, nil
	}
	owner, err := l.svcCtx.UserModel.FindSessionByID(l.ctx, id)
	if err != nil || !CanManageMCP(l.ctx, l.svcCtx, owner) {
		return nil, err
	}
	return owner, nil
}

// MCPTokenGrant is only reachable through the strict preview/issue routes.
// Re-resolve the actual grant on issue, never serialize an administrator's
// session privileges or accept a wildcard from the caller.
func (l *UserProfileLogic) MCPTokenGrant(req *types.UserTokenCreateReq, preview, detail bool) (any, error) {
	event := model.MCPAudit{ActorId: middleware.GetUserId(l.ctx), Action: "client.create", OrgIDs: req.OrgIDs}
	code := 500
	if !preview {
		defer func() { recordClientChange(l.ctx, l.svcCtx, event, code) }()
	}
	fail := func(c int, msg string) (any, error) {
		code = c
		return &types.BaseResp{Code: c, Msg: msg}, nil
	}
	name := strings.TrimSpace(req.Name)
	expires, err := tokenExpiration(req.ExpiresType, req.ExpiresAt, time.Now())
	grant := &model.MCPGrant{Version: model.MCPGrantVersion, Tools: req.MCPTools, Platform: req.PlatformSummary}
	ids, orgErr := model.GrantOrganizations(req.OrgIDs)
	if req.Kind != "mcp" || req.ResourceMode != "" || req.Scopes != nil || req.MCPOrgIDs != nil ||
		req.ReviewedRoutes != nil || (req.ReviewedRevision == nil) != preview || !grant.Valid() ||
		name == "" || len(name) > 256 || privateTokenLabel(name) ||
		req.ExpiresType == "" || err != nil || orgErr != nil {
		return fail(400, "请核对 MCP 凭据名称、授权组织、工具和有效期")
	}
	owner, err := l.mcpIssuer()
	if err != nil {
		return fail(503, "暂时无法核对签发人")
	}
	if owner == nil || (grant.Platform && owner.Role != model.RoleSuperadmin) {
		return fail(403, "需要 MCP 管理权限")
	}
	cfg, err := model.LoadMCPConfig(l.ctx, l.svcCtx.MongoDB)
	if err != nil {
		return fail(503, "无法核验 MCP 策略")
	}
	if !preview && *req.ReviewedRevision != cfg.Revision {
		return fail(409, "MCP 策略已变化，请重新复核")
	}
	role, err := l.svcCtx.ConsoleRole(l.ctx, owner.Role)
	if err != nil {
		return fail(503, "暂时无法核对签发权限")
	}
	if !cfg.Enabled || role == nil || role.Name != owner.Role {
		return fail(403, "MCP 不可用或无签发权限")
	}
	allowed := middleware.MCPAllowedTools(role, cfg.AllowedTools, detail)
	grant.Revision = cfg.Revision
	grant.Tools = model.IntersectMCP(allowed, req.MCPTools)
	if len(grant.Tools) != len(req.MCPTools) {
		return fail(403, "所选工具超出当前可用范围")
	}
	orgs, err := model.FindGrantOrganizations(l.ctx, l.svcCtx.MongoDB, ids)
	if err != nil {
		return fail(503, "暂时无法核对组织")
	}
	if len(orgs) != len(ids) || slices.ContainsFunc(orgs, func(o model.GrantOrganization) bool { return o.Status != model.StatusEnable }) {
		return fail(400, "授权组织已停用或不存在")
	}
	if preview {
		return &MCPTokenPreview{Revision: cfg.Revision, MCPTools: grant.Tools, Organizations: orgs, PlatformSummary: grant.Platform}, nil
	}
	plain, err := model.GenerateMCPKey()
	if err != nil {
		return fail(500, "生成密钥失败")
	}
	doc := &model.UserToken{
		Name: name, UserId: owner.Id, SessionVersion: owner.SessionVersion, Status: model.StatusEnable,
		TokenHash: model.HashPAT(plain), Prefix: model.PATPrefixOf(plain), ExpiresAt: expires,
		Scopes: []string{model.MCPScope}, MCPOrgIDs: req.OrgIDs, MCPGrant: grant,
	}
	resp, err := l.persistCredential(doc, plain, req.OrgIDs)
	if resp != nil {
		code, event.TokenId, event.ClientName = resp.Code, resp.Id, name
	}
	return resp, err
}

func (l *UserProfileLogic) MCPTokenList(req MCPClientsRequest, allOwners bool) (MCPClientsResponse, error) {
	owner, err := l.mcpIssuer()
	if err != nil {
		return MCPClientsResponse{Code: 503, Msg: "暂时无法核对签发人"}, nil
	}
	if owner == nil || (allOwners && owner.Role != model.RoleSuperadmin) {
		return MCPClientsResponse{Code: 403, Msg: "没有查看此范围凭据的权限"}, nil
	}
	return listMCPGrants(l.ctx, l.svcCtx, owner, req, true, allOwners)
}

func (l *UserProfileLogic) changeMCPToken(req *types.UserTokenSetStatusReq, actorID primitive.ObjectID) (*types.BaseResp, error) {
	owner, err := l.mcpIssuer()
	if err != nil {
		return &types.BaseResp{Code: 503, Msg: "暂时无法核对签发人"}, nil
	}
	if owner == nil || owner.Id != actorID {
		return &types.BaseResp{Code: 403, Msg: "没有管理凭据的权限"}, nil
	}
	id, err := primitive.ObjectIDFromHex(req.Id)
	if err != nil || id.IsZero() || req.Revision == nil {
		return &types.BaseResp{Code: 400, Msg: "缺少凭据或版本"}, nil
	}
	filter := MCPClientFilter(owner)
	filter["_id"] = id
	doc, err := readClientDoc(l.ctx, l.svcCtx, filter, req.Status)
	if err != nil {
		return &types.BaseResp{Code: 503, Msg: "暂时无法读取凭据"}, nil
	}
	if doc == nil {
		return &types.BaseResp{Code: 404, Msg: "凭据不存在"}, nil
	}
	change := MCPClientChange{ID: req.Id, Status: req.Status, Revision: req.Revision}
	result := changeMCPClient(l.ctx, l.svcCtx, owner, change, clientStatusAction(req.Status), doc)
	return &result, nil
}
