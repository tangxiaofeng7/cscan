package logic

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"

	"cscan/api/internal/middleware"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func constrainTokenRows(ctx context.Context, filter bson.M) bson.M {
	if grant := middleware.TokenGrant(ctx); grant != nil {
		// Keep caller filters (including $or and org_id) inside the intersection.
		return bson.M{"$and": bson.A{filter, bson.M{"org_id": bson.M{"$in": grant.OrgIDs}}}}
	}
	return filter
}

func tokenAllowsRow(ctx context.Context, orgID string) bool {
	grant := middleware.TokenGrant(ctx)
	return grant == nil || slices.Contains(grant.OrgIDs, orgID)
}

type TokenPreview struct {
	types.BaseResp
	Routes        []string                  `json:"routes"`
	Organizations []model.GrantOrganization `json:"organizations"`
}

func privateTokenLabel(name string) bool {
	return strings.IndexFunc(name, unicode.IsControl) >= 0 || model.PrivateSetting(name)
}

// Keep historical grants intact. Their display names can contain pasted credentials.
func tokenDisplayName(name string) string {
	if privateTokenLabel(name) {
		return "[redacted]"
	}
	return name
}

func (l *UserProfileLogic) PreviewToken(req *types.UserTokenCreateReq) (*TokenPreview, error) {
	if middleware.GetUserId(l.ctx) == "" || middleware.GetTokenId(l.ctx) != "" {
		return &TokenPreview{BaseResp: types.BaseResp{Code: 403, Msg: "请使用登录会话"}}, nil
	}
	name := strings.TrimSpace(req.Name)
	_, expiryErr := tokenExpiration(req.ExpiresType, req.ExpiresAt, time.Now())
	if req.Kind != "api" || name == "" || len(name) > 256 || privateTokenLabel(name) || expiryErr != nil ||
		req.ExpiresType == "" || len(req.Scopes) == 0 || len(req.MCPOrgIDs) != 0 ||
		(req.ResourceMode != "organizations" && req.ResourceMode != "account") {
		return &TokenPreview{BaseResp: types.BaseResp{Code: 400, Msg: "请核对凭据名称、有效期和授权范围"}}, nil
	}
	scopes, code, msg := normalizeScopes(req.Scopes)
	if code != 0 {
		return &TokenPreview{BaseResp: types.BaseResp{Code: code, Msg: msg}}, nil
	}
	if slices.Contains(scopes, model.MCPScope) {
		return &TokenPreview{BaseResp: types.BaseResp{Code: 400, Msg: "个人令牌不可用于 MCP"}}, nil
	}
	return l.resolveTokenGrant(req, scopes)
}

// The same live catalog is resolved at review and at issuance. A preview
// carries no authority and is never accepted as input to the issuer.
func (l *UserProfileLogic) resolveTokenGrant(req *types.UserTokenCreateReq, scopes []string) (*TokenPreview, error) {
	fail := func(code int, msg string) (*TokenPreview, error) {
		return &TokenPreview{BaseResp: types.BaseResp{Code: code, Msg: msg}}, nil
	}
	bounded := req.ResourceMode == "organizations" || (req.ResourceMode == "" && req.OrgIDs != nil)
	if !bounded && (req.OrgIDs != nil || (req.ResourceMode != "" && req.ResourceMode != "account")) {
		return fail(400, "组织授权方式无效")
	}
	catalog, err := l.UserTokenScopeList()
	if err != nil {
		return nil, err
	}
	if catalog.Code != 0 {
		return fail(catalog.Code, catalog.Msg)
	}
	if !canIssueScopes(catalog, scopes) {
		return fail(403, "请核对当前账号的可用权限")
	}
	out := &TokenPreview{Routes: []string{}, Organizations: []model.GrantOrganization{}}
	all := slices.Contains(scopes, "*")
	matched := make(map[string]bool)
	for _, group := range catalog.Groups {
		for _, route := range group.Routes {
			if bounded && !route.OrgBound {
				continue
			}
			if !all && slices.ContainsFunc(route.Actions, func(action string) bool {
				return !slices.Contains(scopes, group.Value+":"+action)
			}) {
				continue
			}
			for _, action := range route.Actions {
				matched[group.Value+":"+action] = true
			}
			out.Routes = append(out.Routes, route.Method+" "+route.Path)
		}
	}
	if !bounded {
		return out, nil
	}
	if all || len(out.Routes) == 0 || slices.ContainsFunc(scopes, func(scope string) bool { return !matched[scope] }) {
		return fail(400, "请选择可按组织隔离的权限")
	}
	rows, failure := l.activeGrantOrganizations(req.OrgIDs)
	if failure != nil {
		return fail(failure.Code, failure.Msg)
	}
	out.Organizations = rows
	return out, nil
}

// Review, issuance and reactivation require the entire grant to be valid.
// An already active token still uses the live intersection on each request.
func (l *UserProfileLogic) activeGrantOrganizations(raw []string) ([]model.GrantOrganization, *types.BaseResp) {
	ids, err := model.GrantOrganizations(raw)
	if err != nil {
		return nil, &types.BaseResp{Code: 400, Msg: err.Error()}
	}
	rows, err := model.FindGrantOrganizations(l.ctx, l.svcCtx.MongoDB, ids)
	if err != nil {
		return nil, &types.BaseResp{Code: 503, Msg: "无法核对授权组织"}
	}
	if len(rows) != len(ids) || slices.ContainsFunc(rows, func(o model.GrantOrganization) bool { return o.Status != model.StatusEnable }) {
		return nil, &types.BaseResp{Code: 400, Msg: "所选组织已停用或不存在，请重新选择"}
	}
	return rows, nil
}

func (l *UserProfileLogic) tokenOrgNames(items []types.UserTokenListItem) (map[string]string, error) {
	var ids []primitive.ObjectID
	for _, item := range items {
		if len(item.OrgIDs) == 0 {
			continue
		}
		orgs, err := model.GrantOrganizations(item.OrgIDs)
		if err == nil {
			ids = append(ids, orgs...)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	catalog, err := l.UserTokenScopeList()
	if err != nil || catalog.Code != 0 || !slices.ContainsFunc(catalog.Groups, func(g types.UserTokenScopeGroup) bool {
		return g.Value == "organization" && slices.Contains(g.Actions, "read")
	}) {
		return nil, err
	}
	rows, err := model.FindGrantOrganizations(l.ctx, l.svcCtx.MongoDB, ids)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(rows))
	for _, org := range rows {
		names[org.ID.Hex()] = org.Name
	}
	return names, nil
}
