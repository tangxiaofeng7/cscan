package logic

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type UserProfileLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUserProfileLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UserProfileLogic {
	return &UserProfileLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// UserProfileGet 返回当前登录用户的个人信息
func (l *UserProfileLogic) UserProfileGet() (resp *types.UserProfileGetResp, err error) {
	id, err := primitive.ObjectIDFromHex(middleware.GetUserId(l.ctx))
	if err != nil || id.IsZero() {
		return &types.UserProfileGetResp{Code: 401, Msg: "未认证"}, nil
	}
	user, err := l.svcCtx.UserModel.FindProfileByID(l.ctx, id)
	if err != nil {
		logx.Errorf("[Profile] query user failed: %T", err)
		return &types.UserProfileGetResp{Code: 500, Msg: "系统错误"}, nil
	}
	if user == nil {
		return &types.UserProfileGetResp{Code: 404, Msg: "用户不存在"}, nil
	}
	valid, err := l.currentProfileSession(id, user)
	if err != nil {
		logx.Errorf("[Profile] verify session failed: %T", err)
		return &types.UserProfileGetResp{Code: 500, Msg: "系统错误"}, nil
	}
	if !valid {
		return &types.UserProfileGetResp{Code: 401, Msg: "登录已失效，请重新登录"}, nil
	}
	resp = &types.UserProfileGetResp{
		Code:       0,
		Msg:        "success",
		Id:         user.Id.Hex(),
		Username:   user.Username,
		Email:      user.Email,
		Phone:      user.Phone,
		Avatar:     user.Avatar,
		Role:       user.EffectiveRole(),
		Status:     user.Status,
		CreateTime: user.CreateTime.Unix(),
	}
	if user.LastLoginTime != nil {
		resp.LastLoginTime = user.LastLoginTime.Unix()
	}
	return resp, nil
}

// Recheck the token against the profile read without fetching its hash or
// usage history. Revoking one PAT need not change the owner's session version.
func (l *UserProfileLogic) currentProfileSession(owner primitive.ObjectID, user *model.User) (bool, error) {
	if user.Id != owner || user.EffectiveRole() != middleware.GetRole(l.ctx) {
		return false, nil
	}
	tokenID := middleware.GetTokenId(l.ctx)
	if tokenID == "" {
		return currentSelf(l.ctx, user), nil
	}
	if user.Status != model.StatusEnable || l.svcCtx.UserTokenModel == nil {
		return false, nil
	}
	id, err := primitive.ObjectIDFromHex(tokenID)
	if err != nil || id.IsZero() {
		return false, nil
	}
	var token model.UserToken
	filter := bson.M{"_id": id, "user_id": user.Id}
	opts := options.FindOne().SetProjection(bson.M{
		"_id": 1, "user_id": 1, "session_version": 1, "status": 1, "expires_at": 1,
	})
	ctx, cancel := context.WithTimeout(l.ctx, 3*time.Second)
	defer cancel()
	err = l.svcCtx.UserTokenModel.Collection().FindOne(ctx, filter, opts).Decode(&token)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return token.Id == id && token.MatchesOwner(user) && token.Status == model.StatusEnable && !token.Expired(time.Now()), nil
}

var profilePhone = regexp.MustCompile(`^\+?[0-9() -]+$`)

// Preserve omitted fields and allow an explicit blank to clear a contact.
func normalizeProfile(req *types.UserProfileUpdateReq) error {
	if req.Username != "" {
		req.Username = model.TrimUsername(req.Username)
		if req.Username == "" {
			return errors.New("用户名不能为空")
		}
	}
	if req.Email != nil {
		value := strings.TrimSpace(*req.Email)
		if value != "" {
			address, err := mail.ParseAddress(value)
			if len(value) > 254 || err != nil || address.Address != value {
				return errors.New("邮箱地址格式错误或超过254字节")
			}
		}
		req.Email = &value
	}
	if req.Phone != nil {
		value := strings.TrimSpace(*req.Phone)
		if value != "" {
			digits := 0
			for _, r := range value {
				if r >= '0' && r <= '9' {
					digits++
				}
			}
			if len(value) > 32 || digits < 7 || digits > 15 || !profilePhone.MatchString(value) {
				return errors.New("电话号码格式错误，请输入7至15位数字，总长不超过32个字符")
			}
		}
		req.Phone = &value
	}
	return nil
}

// Use the authenticated session, never a version first observed during
// this request. The final write checks it again to close the read/write gap.
func currentSelf(ctx context.Context, user *model.User) bool {
	return user.Status == model.StatusEnable && user.SessionVersion == middleware.GetSessionVersion(ctx)
}

func (l *UserProfileLogic) UserProfileUpdate(req *types.UserProfileUpdateReq) (resp *types.BaseResp, err error) {
	uid := middleware.GetUserId(l.ctx)
	if uid == "" {
		return &types.BaseResp{Code: 401, Msg: "未认证"}, nil
	}
	if err := normalizeProfile(req); err != nil {
		return &types.BaseResp{Code: 400, Msg: err.Error()}, nil
	}
	user, err := l.svcCtx.UserModel.FindById(l.ctx, uid)
	if err != nil {
		logx.Errorf("[Profile] query user failed: %T", err)
		return &types.BaseResp{Code: 500, Msg: "系统错误"}, nil
	}
	if user == nil {
		return &types.BaseResp{Code: 404, Msg: "用户不存在"}, nil
	}
	if !currentSelf(l.ctx, user) {
		return userChanged(), nil
	}
	if req.Avatar != nil && *req.Avatar != "" && *req.Avatar != user.Avatar && !validAvatar(*req.Avatar) {
		return &types.BaseResp{Code: 400, Msg: "头像地址无效"}, nil
	}

	// superadmin 用户名禁止修改
	if user.IsSuperadmin() && req.Username != "" && req.Username != user.Username {
		return &types.BaseResp{Code: 400, Msg: "管理员用户名不可修改"}, nil
	}

	// 用户名非空且变化时，检查冲突
	if req.Username != "" && req.Username != user.Username {
		exist, err := l.svcCtx.UserModel.UsernameTaken(l.ctx, req.Username, user.Id)
		if err != nil {
			logx.Errorf("[Profile] check username conflict failed: %T", err)
			return &types.BaseResp{Code: 500, Msg: "系统错误"}, nil
		}
		if exist {
			return &types.BaseResp{Code: 400, Msg: "用户名已存在"}, nil
		}
	}

	if err := l.svcCtx.UserModel.UpdateProfileFields(l.ctx, uid, middleware.GetSessionVersion(l.ctx), req.Username, req.Email, req.Phone, req.Avatar); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return userChanged(), nil
		}
		logx.Errorf("[Profile] update profile failed: %T", err)
		return &types.BaseResp{Code: 500, Msg: "更新失败"}, nil
	}
	return &types.BaseResp{Code: 0, Msg: "更新成功"}, nil
}

// UserPasswordChange 修改密码：成功后强制重新登录 + 吊销该用户所有 PAT
func (l *UserProfileLogic) UserPasswordChange(req *types.UserPasswordChangeReq) (resp *types.UserPasswordChangeResp, err error) {
	uid := middleware.GetUserId(l.ctx)
	if uid == "" {
		return &types.UserPasswordChangeResp{Code: 401, Msg: "未认证"}, nil
	}
	if req.OldPassword == "" {
		return &types.UserPasswordChangeResp{Code: 400, Msg: "请输入原密码"}, nil
	}
	if err := model.ValidatePasswordStrength(req.NewPassword); err != nil {
		return &types.UserPasswordChangeResp{Code: 400, Msg: err.Error()}, nil
	}
	user, err := l.svcCtx.UserModel.FindById(l.ctx, uid)
	if err != nil {
		logx.Errorf("[Profile] query user failed: %T", err)
		return &types.UserPasswordChangeResp{Code: 500, Msg: "系统错误"}, nil
	}
	if user == nil {
		return &types.UserPasswordChangeResp{Code: 404, Msg: "用户不存在"}, nil
	}
	if !currentSelf(l.ctx, user) {
		return &types.UserPasswordChangeResp{Code: 409, Msg: "账号已变更，请刷新后重试"}, nil
	}
	if !model.CheckPassword(req.OldPassword, user.Password) {
		return &types.UserPasswordChangeResp{Code: 400, Msg: "原密码错误"}, nil
	}
	if req.OldPassword == req.NewPassword {
		return &types.UserPasswordChangeResp{Code: 400, Msg: "新密码不能与原密码相同"}, nil
	}

	if err := l.svcCtx.UserModel.UpdatePassword(l.ctx, user, req.NewPassword); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return &types.UserPasswordChangeResp{Code: 409, Msg: "账号已变更，请刷新后重试"}, nil
		}
		logx.Errorf("[Profile] update password failed: %T", err)
		return &types.UserPasswordChangeResp{Code: 500, Msg: "修改密码失败"}, nil
	}

	// 账号版本已更新，只清理改密前的令牌。
	revokePasswordTokens(l.ctx, l.svcCtx, user)

	return &types.UserPasswordChangeResp{Code: 0, Msg: "密码修改成功，请重新登录", MustReLogin: true}, nil
}

// Older clients supply just the Unix timestamp. An explicit custom selection
// must never fall through to the legacy permanent value of zero.
func tokenExpiration(kind string, unix int64, now time.Time) (*time.Time, error) {
	if (kind == "" || kind == "permanent") && unix == 0 {
		return nil, nil
	}
	if (kind != "" && kind != "custom") || unix <= now.Unix() || unix > 253402300799 {
		return nil, errors.New("请选择有效的未来时间")
	}
	expires := time.Unix(unix, 0)
	return &expires, nil
}

// UserTokenCreate 创建 PAT，明文 token 仅本次返回
func (l *UserProfileLogic) UserTokenCreate(req *types.UserTokenCreateReq) (resp *types.UserTokenCreateResp, err error) {
	return l.issueCredential(req, "")
}

func (l *UserProfileLogic) issueCredential(req *types.UserTokenCreateReq, serviceID string) (resp *types.UserTokenCreateResp, err error) {
	uid := middleware.GetUserId(l.ctx)
	if slices.Contains(req.Scopes, model.MCPScope) || len(req.MCPOrgIDs) > 0 {
		defer func() {
			event := model.MCPAudit{Action: "client.create", ActorId: uid, OrgIDs: req.MCPOrgIDs, ServiceID: serviceID}
			code := 500
			if resp != nil {
				code = resp.Code
				event.TokenId, event.ClientName = resp.Id, resp.Name
			}
			recordClientChange(l.ctx, l.svcCtx, event, code)
		}()
	}
	if uid == "" {
		return &types.UserTokenCreateResp{Code: 401, Msg: "未认证"}, nil
	}
	if req.PlatformSummary || req.MCPTools != nil || req.ReviewedRevision != nil || (req.Kind != "" && req.Kind != "api") {
		return &types.UserTokenCreateResp{Code: 400, Msg: "令牌类型无效"}, nil
	}
	if req.Kind != "api" && (req.ResourceMode != "" || req.OrgIDs != nil || req.ReviewedRoutes != nil) {
		return &types.UserTokenCreateResp{Code: 400, Msg: "组织范围需要明确的个人令牌类型"}, nil
	}
	if req.Kind == "api" && (len(req.Scopes) == 0 || len(req.MCPOrgIDs) > 0 ||
		slices.Contains(req.Scopes, model.MCPScope) || (req.ExpiresType == "" && req.ExpiresAt == 0)) {
		return &types.UserTokenCreateResp{Code: 400, Msg: "请明确个人令牌的权限和有效期"}, nil
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len(name) > 256 {
		return &types.UserTokenCreateResp{Code: 400, Msg: "Token名称不能为空或超过256字节"}, nil
	}
	if privateTokenLabel(name) {
		return &types.UserTokenCreateResp{Code: 400, Msg: "令牌名称不能包含凭据或控制字符"}, nil
	}
	expiresPtr, err := tokenExpiration(req.ExpiresType, req.ExpiresAt, time.Now())
	if err != nil {
		return &types.UserTokenCreateResp{Code: 400, Msg: err.Error()}, nil
	}
	oid, err := primitive.ObjectIDFromHex(uid)
	if err != nil {
		return &types.UserTokenCreateResp{Code: 400, Msg: "用户ID无效"}, nil
	}

	scopes, code, msg := normalizeScopes(req.Scopes)
	if code != 0 {
		return &types.UserTokenCreateResp{Code: code, Msg: msg}, nil
	}
	if middleware.GetTokenId(l.ctx) != "" {
		return &types.UserTokenCreateResp{Code: 403, Msg: "请登录后签发 Token"}, nil
	}
	var grant *model.APIGrant
	if req.Kind == "api" {
		preview, err := l.resolveTokenGrant(req, scopes)
		if err != nil {
			return nil, err
		}
		if preview.Code != 0 {
			return &types.UserTokenCreateResp{Code: preview.Code, Msg: preview.Msg}, nil
		}
		// Reviewed routes can reject stale requests, never add a grant.
		if req.ReviewedRoutes != nil && !slices.Equal(req.ReviewedRoutes, preview.Routes) {
			return &types.UserTokenCreateResp{Code: 409, Msg: "接口范围已变化，请重新复核"}, nil
		}
		if len(preview.Organizations) > 0 {
			grant = &model.APIGrant{OrgIDs: slices.Clone(req.OrgIDs), Routes: preview.Routes}
		}
	}
	version := middleware.GetSessionVersion(l.ctx)
	var orgIDs []string
	var mcpGrant *model.MCPGrant
	if scopes[0] == model.MCPScope {
		owner, err := l.svcCtx.UserModel.FindSessionByID(l.ctx, oid)
		if err != nil {
			return &types.UserTokenCreateResp{Code: 500, Msg: "查询签发人失败"}, nil
		}
		if !CanManageMCP(l.ctx, l.svcCtx, owner) {
			return &types.UserTokenCreateResp{Code: 403, Msg: "仅具备 MCP 管理权限的内置管理员可签发 MCP Token"}, nil
		}
		if check := validateMCPOrgs(l.ctx, l.svcCtx, req.MCPOrgIDs); check.Code != 0 {
			return &types.UserTokenCreateResp{Code: check.Code, Msg: check.Msg}, nil
		}
		service, check := resolveServiceGrant(l.ctx, l.svcCtx, owner, serviceID, req.MCPOrgIDs)
		if check.Code != 0 {
			return &types.UserTokenCreateResp{Code: check.Code, Msg: check.Msg}, nil
		}
		orgIDs = req.MCPOrgIDs
		cfg, err := model.LoadMCPConfig(l.ctx, l.svcCtx.MongoDB)
		if err != nil {
			return &types.UserTokenCreateResp{Code: 503, Msg: "无法核验 MCP 策略"}, nil
		}
		mcpGrant = model.LegacyMCPGrant(cfg, service, orgIDs)
		if !mcpGrant.Valid() {
			return &types.UserTokenCreateResp{Code: 400, Msg: "未授权任何 MCP 工具或组织"}, nil
		}
	} else if len(req.MCPOrgIDs) > 0 {
		return &types.UserTokenCreateResp{Code: 400, Msg: "组织授权仅适用于 MCP 专用 Token"}, nil
	}

	plain, err := model.GeneratePAT()
	if err != nil {
		logx.Errorf("[PAT] generate token failed: %T", err)
		return &types.UserTokenCreateResp{Code: 500, Msg: "生成Token失败"}, nil
	}

	doc := &model.UserToken{
		SessionVersion: version,
		APIGrant:       grant,
		MCPGrant:       mcpGrant,
		MCPServiceID:   serviceID,
		MCPOrgIDs:      orgIDs,
		UserId:         oid,
		Name:           name,
		TokenHash:      model.HashPAT(plain),
		Prefix:         model.PATPrefixOf(plain),
		Scopes:         scopes,
		ExpiresAt:      expiresPtr,
		Status:         model.StatusEnable,
	}
	return l.persistCredential(doc, plain, req.OrgIDs)
}

func (l *UserProfileLogic) persistCredential(doc *model.UserToken, plain string, orgIDs []string) (*types.UserTokenCreateResp, error) {
	if err := l.svcCtx.UserTokenModel.Insert(l.ctx, doc); err != nil {
		if errors.Is(err, model.ErrGrantOrgUnavailable) {
			return &types.UserTokenCreateResp{Code: 409, Msg: "组织已变化，请重新核对授权"}, nil
		}
		if errors.Is(err, model.ErrTokenQuota) {
			return &types.UserTokenCreateResp{Code: 400, Msg: tokenQuotaMessage()}, nil
		}
		// MongoDB duplicate key errors can contain the token hash.
		logx.Error("[PAT] insert token failed")
		return &types.UserTokenCreateResp{Code: 500, Msg: "创建Token失败"}, nil
	}

	resp := &types.UserTokenCreateResp{
		OrgIDs:     orgIDs,
		ServiceID:  doc.MCPServiceID,
		Code:       0,
		Msg:        "创建成功",
		Token:      plain,
		Id:         doc.Id.Hex(),
		Name:       doc.Name,
		Prefix:     doc.Prefix,
		Scopes:     doc.Scopes,
		CreateTime: doc.CreateTime.Unix(),
	}
	if doc.ExpiresAt != nil {
		resp.ExpiresAt = doc.ExpiresAt.Unix()
	}
	if doc.MCPGrant != nil && doc.MCPGrant.Version == model.MCPGrantVersion {
		resp.Kind, resp.MCPTools = "mcp", doc.MCPGrant.Tools
		resp.PlatformSummary = doc.MCPGrant.Platform
	}
	return resp, nil
}

func tokenQuotaMessage() string {
	return fmt.Sprintf("每个用户最多 %d 个有效 Token", model.MaxTokensPerUser)
}

// Explicit grants must be available to this role and authorize at least one
// route. Some routes require two actions in the same group.
func canIssueScopes(catalog *types.UserTokenScopeListResp, scopes []string) bool {
	if len(scopes) == 1 && scopes[0] == "*" {
		return true
	}
	selected := make(map[string]bool, len(scopes))
	for _, scope := range scopes {
		if !slices.ContainsFunc(catalog.List, func(item types.UserTokenScopeItem) bool { return item.Value == scope }) {
			return false
		}
		selected[scope] = true
	}
	for _, group := range catalog.Groups {
		for _, route := range group.Routes {
			if !slices.ContainsFunc(route.Actions, func(action string) bool { return !selected[group.Value+":"+action] }) {
				return true
			}
		}
	}
	return false
}

// normalizeScopes 归一化 PAT scopes
//   - 空 / ["*"] → ["*"]（全量）
//   - 否则去重 + 校验每个 scope 是否在白名单内
func normalizeScopes(raw []string) ([]string, int, string) {
	// Keep this scope separate from the CRUD matrix, including "select all".
	if slices.Contains(raw, model.MCPScope) {
		if len(raw) != 1 {
			return nil, 400, "MCP 专用 Token 不可混用其他权限"
		}
		return raw, 0, ""
	}
	if len(raw) == 0 {
		return []string{"*"}, 0, ""
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		if s == "*" {
			if len(raw) != 1 {
				return nil, 400, "全部权限不可与指定权限混用"
			}
			return []string{"*"}, 0, ""
		}
		if !middleware.ValidScope(s) {
			return nil, 400, "未知的API分组"
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	if len(out) == 0 {
		return []string{"*"}, 0, ""
	}
	return out, 0, ""
}

// UserTokenList preserves the permission-filtered response for legacy clients.
func (l *UserProfileLogic) UserTokenList() (resp *types.UserTokenListResp, err error) {
	return l.userTokenList(false)
}

func (l *UserProfileLogic) PersonalAPITokens() (*types.UserTokenListResp, error) {
	return l.userTokenList(true)
}

func (l *UserProfileLogic) userTokenList(apiOnly bool) (*types.UserTokenListResp, error) {
	uid := middleware.GetUserId(l.ctx)
	if uid == "" {
		return &types.UserTokenListResp{Code: 401, Msg: "未认证"}, nil
	}
	oid, err := primitive.ObjectIDFromHex(uid)
	if err != nil {
		return &types.UserTokenListResp{Code: 400, Msg: "用户ID无效"}, nil
	}
	docs, err := l.svcCtx.UserTokenModel.FindByUserId(l.ctx, oid)
	if err != nil {
		logx.Errorf("[PAT] list user tokens failed: %T", err)
		return &types.UserTokenListResp{Code: 500, Msg: "系统错误"}, nil
	}
	list := make([]types.UserTokenListItem, 0, len(docs))
	// A general PAT cannot use the legacy profile page to enumerate delegated
	// clients or their organization grants.
	canViewMCP := false
	version := middleware.GetSessionVersion(l.ctx)
	if !apiOnly && middleware.GetTokenId(l.ctx) == "" && slices.ContainsFunc(docs, func(d *model.UserToken) bool {
		return slices.Contains(d.Scopes, model.MCPScope)
	}) {
		owner, err := l.svcCtx.UserModel.FindSessionByID(l.ctx, oid)
		if err != nil {
			return &types.UserTokenListResp{Code: 500, Msg: "查询令牌所有者失败"}, nil
		}
		canViewMCP = CanManageMCP(l.ctx, l.svcCtx, owner)
	}
	now := time.Now()
	used := 0
	for _, d := range docs {
		if d.Status == model.StatusEnable && d.SessionVersion == version && !d.Expired(now) {
			used++
		}
		isMCP := d.IsMCPCredential()
		if isMCP && (!canViewMCP || !d.AcceptsMCPKey(model.PATPrefix)) {
			continue
		}
		item := types.UserTokenListItem{
			Id:         d.Id.Hex(),
			Name:       tokenDisplayName(d.Name),
			Prefix:     model.PATPrefixOf(d.Prefix),
			Scopes:     d.Scopes,
			Status:     d.Status,
			CreateTime: d.CreateTime.Unix(),
		}
		if isMCP {
			item.MCPOrgIDs = d.MCPOrgIDs
		} else if d.APIGrant != nil {
			item.ResourceMode, item.OrgIDs, item.Routes = "organizations", d.APIGrant.OrgIDs, d.APIGrant.Routes
		} else {
			item.ResourceMode = "account"
		}
		if d.ExpiresAt != nil {
			item.ExpiresAt = d.ExpiresAt.Unix()
			if d.Expired(now) {
				item.Status = "expired"
			}
		}
		if d.SessionVersion != version {
			item.Status = "revoked"
		}
		if d.LastUsedAt != nil {
			item.LastUsedAt = d.LastUsedAt.Unix()
		}
		item.LastUsedIP = d.LastUsedIP
		list = append(list, item)
	}
	names, err := l.tokenOrgNames(list)
	if err != nil {
		return &types.UserTokenListResp{Code: 503, Msg: "暂时无法核对组织"}, nil
	}
	return &types.UserTokenListResp{Code: 0, Msg: "success", List: list, Used: used, Limit: model.MaxTokensPerUser, OrgNames: names}, nil
}

// UserTokenSetStatus 切换当前用户指定 PAT 的启用状态（enable / disable）
func (l *UserProfileLogic) UserTokenSetStatus(req *types.UserTokenSetStatusReq) (resp *types.BaseResp, err error) {
	uid := middleware.GetUserId(l.ctx)
	if uid == "" {
		return &types.BaseResp{Code: 401, Msg: "未认证"}, nil
	}
	if req.Id == "" {
		return &types.BaseResp{Code: 400, Msg: "Token ID不能为空"}, nil
	}
	tokId, err := primitive.ObjectIDFromHex(req.Id)
	if err != nil {
		return &types.BaseResp{Code: 400, Msg: "Token ID无效"}, nil
	}
	userOid, err := primitive.ObjectIDFromHex(uid)
	if err != nil {
		return &types.BaseResp{Code: 400, Msg: "用户ID无效"}, nil
	}
	filter := bson.M{"_id": tokId, "user_id": userOid}
	if req.Kind == "mcp" {
		return l.changeMCPToken(req, userOid)
	}
	if req.Revision != nil {
		return &types.BaseResp{Code: 400, Msg: "令牌类型无效"}, nil
	}
	filter["mcp_grant.version"] = bson.M{"$ne": model.MCPGrantVersion}
	if req.Kind == "api" {
		filter["scopes"] = bson.M{"$ne": model.MCPScope}
	} else if req.Kind != "" {
		return &types.BaseResp{Code: 400, Msg: "令牌类型无效"}, nil
	}
	tok, err := readClientDoc(l.ctx, l.svcCtx, filter, req.Status)
	if err != nil {
		logx.Errorf("[PAT] query token failed: %T", err)
		return &types.BaseResp{Code: 500, Msg: "系统错误"}, nil
	}
	if tok == nil || (tok.IsMCPCredential() && (req.Kind == "api" || strings.HasPrefix(tok.Prefix, model.MCPKeyPrefix))) {
		return &types.BaseResp{Code: 404, Msg: "Token不存在"}, nil
	}
	if tok.IsMCPCredential() {
		action := clientStatusAction(req.Status)
		var owner *model.User
		if middleware.GetTokenId(l.ctx) == "" {
			owner, err = l.svcCtx.UserModel.FindSessionByID(l.ctx, userOid)
			if err != nil {
				recordClientChange(l.ctx, l.svcCtx, model.MCPAudit{Action: action, ActorId: uid, TokenId: tok.Id.Hex()}, 500)
				return &types.BaseResp{Code: 500, Msg: "查询令牌所有者失败"}, nil
			}
		}
		if !CanManageMCP(l.ctx, l.svcCtx, owner) {
			recordClientChange(l.ctx, l.svcCtx, model.MCPAudit{Action: action, ActorId: uid, TokenId: tok.Id.Hex()}, 403)
			return &types.BaseResp{Code: 403, Msg: "没有 MCP 管理权限"}, nil
		}
		change := MCPClientChange{ID: tok.Id.Hex(), Status: req.Status, Revision: &tok.Revision}
		result := changeMCPClient(l.ctx, l.svcCtx, owner, change, action, tok)
		return &result, nil
	}
	version := middleware.GetSessionVersion(l.ctx)
	if middleware.GetTokenId(l.ctx) != "" || tok.SessionVersion != version {
		return &types.BaseResp{Code: 403, Msg: "令牌已失效或没有修改权限"}, nil
	}
	filter["session_version"] = model.TokenVersionFilter(version)
	if req.Status != model.StatusEnable && req.Status != model.StatusDisable {
		return &types.BaseResp{Code: 400, Msg: "状态值无效"}, nil
	}
	if req.Status == model.StatusEnable && tok.Expired(time.Now()) {
		return &types.BaseResp{Code: 400, Msg: "Token已过期"}, nil
	}
	if tok.Status == req.Status {
		return &types.BaseResp{Code: 0, Msg: "success"}, nil
	}
	// A disable must remain possible even if a referenced organization is gone.
	filter["scopes"] = bson.M{"$ne": model.MCPScope}
	if req.Status == model.StatusEnable {
		// Bind quota acquisition to the grant that was just checked. A nil
		// grant also matches legacy account tokens with no api_grant field.
		if grant := tok.APIGrant; grant != nil {
			if _, failure := l.activeGrantOrganizations(grant.OrgIDs); failure != nil {
				return failure, nil
			}
			filter["api_grant.org_ids"] = grant.OrgIDs
			filter["api_grant.routes"] = grant.Routes
		} else {
			filter["api_grant"] = nil
		}
		filter["scopes"] = tok.Scopes
		filter["expires_at"] = tok.ExpiresAt
		if tok.ExpiresAt != nil {
			filter["$expr"] = bson.M{"$gt": bson.A{"$expires_at", "$$NOW"}}
		}
	}
	filter["status"] = tok.Status
	update := bson.M{"$set": bson.M{"status": req.Status, "update_time": time.Now()}}
	var result *mongo.UpdateResult
	if req.Status == model.StatusEnable {
		result, err = l.svcCtx.UserTokenModel.EnableWithQuota(l.ctx, userOid, version, filter, update)
		if errors.Is(err, model.ErrGrantOrgUnavailable) {
			return &types.BaseResp{Code: 409, Msg: "组织已变化，请重新核对授权"}, nil
		}
		if errors.Is(err, model.ErrTokenQuota) {
			return &types.BaseResp{Code: 400, Msg: tokenQuotaMessage()}, nil
		}
	} else {
		result, err = l.svcCtx.UserTokenModel.Collection().UpdateOne(l.ctx, filter, update)
	}
	if err != nil {
		logx.Errorf("[PAT] set token status failed: %T", err)
		return &types.BaseResp{Code: 500, Msg: "操作失败"}, nil
	}
	if result.MatchedCount == 0 {
		return &types.BaseResp{Code: 409, Msg: "Token已变更，请刷新后重试"}, nil
	}
	return &types.BaseResp{Code: 0, Msg: "success"}, nil
}

// UserTokenScopeList keeps the flat list and the grouped picker in sync.
func (l *UserProfileLogic) UserTokenScopeList() (resp *types.UserTokenScopeListResp, err error) {
	name := middleware.GetRole(l.ctx)
	role, err := l.svcCtx.ConsoleRole(l.ctx, name)
	if err != nil {
		return &types.UserTokenScopeListResp{Code: 503, Msg: "暂时无法确认权限"}, nil
	}
	if name == "" || role == nil || role.Name != name {
		return &types.UserTokenScopeListResp{Code: 403, Msg: "无法确认当前角色"}, nil
	}
	catalog := middleware.TokenScopeRoutes(role)
	groups := middleware.ScopeGroups()
	actions := middleware.ScopeActions()

	groupList := make([]types.UserTokenScopeGroup, 0, len(groups))
	flat := make([]types.UserTokenScopeItem, 0, len(groups)*len(actions))
	for _, g := range groups {
		routes := catalog[g.Value]
		if len(routes) == 0 {
			continue
		}
		group := types.UserTokenScopeGroup{
			Value: string(g.Value), Label: g.Label, Description: g.Description, Routes: routes,
		}
		for _, a := range actions {
			if !slices.ContainsFunc(routes, func(r types.UserTokenScopeRoute) bool { return slices.Contains(r.Actions, a) }) {
				continue
			}
			group.Actions = append(group.Actions, a)
			flat = append(flat, types.UserTokenScopeItem{
				Value:       string(g.Value) + ":" + a,
				Label:       g.PermissionLabel(a),
				Description: g.Description,
			})
		}
		groupList = append(groupList, group)
	}
	return &types.UserTokenScopeListResp{
		OrgLimit: model.MaxGrantOrgs,
		Code:     0,
		Msg:      "success",
		List:     flat,
		Groups:   groupList,
		Actions:  actions,
	}, nil
}
