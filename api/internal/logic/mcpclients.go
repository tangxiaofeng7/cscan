package logic

import (
	"context"
	"errors"
	"math"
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

type MCPClientsRequest struct {
	ServiceID string `json:"serviceId,omitempty"`
	Page      int    `json:"page"`
	PageSize  int    `json:"pageSize"`
	Keyword   string `json:"keyword"`
	OrgID     string `json:"orgId,omitempty"`
}

type MCPClientCreate struct {
	ServiceID   string   `json:"serviceId,omitempty"`
	Name        string   `json:"name"`
	MCPOrgIDs   []string `json:"mcpOrgIds"`
	ExpiresType string   `json:"expiresType"`
	ExpiresAt   int64    `json:"expiresAt"`
}

// CreateMCPClient fixes the scope on the server. Use the same issuer as legacy
// integrations for membership, quota, one-time disclosure and audit checks.
func CreateMCPClient(ctx context.Context, s *svc.ServiceContext, _ *model.User, req MCPClientCreate) (*types.UserTokenCreateResp, error) {
	if req.ExpiresType == "" {
		// Missing expiry must not silently turn a limited key into a permanent one.
		req.ExpiresType = "custom"
	}
	return NewUserProfileLogic(ctx, s).issueCredential(&types.UserTokenCreateReq{
		Name: req.Name, Scopes: []string{model.MCPScope}, MCPOrgIDs: req.MCPOrgIDs,
		ExpiresType: req.ExpiresType, ExpiresAt: req.ExpiresAt,
	}, req.ServiceID)
}

type MCPClientChange struct {
	ID        string   `json:"id"`
	MCPOrgIDs []string `json:"mcpOrgIds,omitempty"`
	Status    string   `json:"status,omitempty"`
	Revision  *int64   `json:"revision"`
}

type MCPClientsResponse struct {
	Code  int         `json:"code"`
	Msg   string      `json:"msg"`
	Total int64       `json:"total"`
	List  []MCPClient `json:"list"`
	Used  int64       `json:"used"`
	Limit int         `json:"limit"`
}

type MCPClientOrganization struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Status         string `json:"status"`
	OutsideService bool   `json:"outsideService,omitempty"`
}

type MCPClient struct {
	PlatformSummary bool                    `json:"platformSummary,omitempty"`
	MCPTools        []string                `json:"mcpTools,omitempty"`
	Legacy          bool                    `json:"legacy,omitempty"`
	Unverified      bool                    `json:"unverified,omitempty"`
	ServiceID       string                  `json:"serviceId,omitempty"`
	ServiceName     string                  `json:"serviceName,omitempty"`
	ServiceActive   bool                    `json:"serviceActive,omitempty"`
	ID              string                  `json:"id"`
	Name            string                  `json:"name"`
	Prefix          string                  `json:"prefix"`
	Status          string                  `json:"status"`
	Owner           string                  `json:"owner"`
	UserID          string                  `json:"userId"`
	MCPOrgIDs       []string                `json:"mcpOrgIds"`
	Organizations   []MCPClientOrganization `json:"organizations"`
	ExpiresAt       int64                   `json:"expiresAt"`
	LastUsedAt      int64                   `json:"lastUsedAt"`
	LastUsedIP      string                  `json:"lastUsedIp"`
	CreateTime      int64                   `json:"createTime"`
	Revision        int64                   `json:"revision"`
	CanEdit         bool                    `json:"canEdit"`
}

// Pre-existing grants have no mcp_revision and start at revision zero.
type mcpClientDoc struct {
	model.UserToken `bson:",inline"`
	Revision        int64 `bson:"mcp_revision"`
}

func mcpAdmin(ctx context.Context, actor *model.User) bool {
	return actor != nil && !actor.Id.IsZero() && actor.Status == model.StatusEnable &&
		actor.SessionVersion == middleware.GetSessionVersion(ctx) &&
		actor.IsSuperadmin() && middleware.GetTokenId(ctx) == "" && middleware.GetUserId(ctx) == actor.Id.Hex()
}

// CanManageMCP applies the same live menu policy to management and profile
// requests. Missing and empty menus have no grants.
func CanManageMCP(ctx context.Context, s *svc.ServiceContext, actor *model.User) bool {
	if !mcpAdmin(ctx, actor) || actor.Role != middleware.GetRole(ctx) {
		return false
	}
	if actor.Role == model.RoleSuperadmin {
		return true
	}
	if s == nil || s.RoleModel == nil {
		return false
	}
	role, err := s.RoleModel.FindByName(ctx, actor.Role)
	return err == nil && role != nil && slices.Contains(role.MenuPaths, "/settings-mcp")
}

// MCPClientFilter applies the live ownership boundary to delegated credentials.
func MCPClientFilter(actor *model.User) bson.M {
	if !actor.IsSuperadmin() || actor.Status != model.StatusEnable || actor.Id.IsZero() {
		return bson.M{"_id": bson.M{"$in": bson.A{}}}
	}
	// Array equality is deliberate: a mixed-scope PAT must not match.
	filter := bson.M{"scopes": bson.A{model.MCPScope}}
	if actor.Role != "superadmin" {
		filter["user_id"] = actor.Id
	}
	return filter
}

// Historical management endpoints must not expose new credentials, even in totals.
func LegacyMCPClientFilter(actor *model.User) bson.M {
	filter := MCPClientFilter(actor)
	filter["mcp_grant.version"] = model.LegacyMCPVersion
	return filter
}

func clientProjection() bson.M {
	return bson.M{"token_hash": 0, "plain_token": 0}
}

func ListMCPClients(ctx context.Context, s *svc.ServiceContext, user *model.User, req MCPClientsRequest) (MCPClientsResponse, error) {
	return listMCPGrants(ctx, s, user, req, false, true)
}

func listMCPGrants(ctx context.Context, s *svc.ServiceContext, user *model.User, req MCPClientsRequest, profile, allOwners bool) (MCPClientsResponse, error) {
	out := MCPClientsResponse{Code: 500, Msg: "查询凭据失败", List: []MCPClient{}}
	if !mcpAdmin(ctx, user) {
		out.Code, out.Msg = 403, "仅允许启用的内置管理员登录后管理客户端"
		return out, nil
	}
	filter := MCPClientFilter(user)
	if !profile {
		filter = LegacyMCPClientFilter(user)
	}
	if !allOwners {
		filter["user_id"] = user.Id
	}
	if req.ServiceID != "" {
		if _, ok := model.MCPServiceID(req.ServiceID); !ok {
			out.Code, out.Msg = 400, "服务 ID 无效"
			return out, nil
		}
		filter["mcp_service_id"] = req.ServiceID
	}
	if req.OrgID != "" {
		if _, err := model.MCPOrganizations([]string{req.OrgID}); err != nil {
			out.Code, out.Msg = 400, "组织 ID 无效"
			return out, nil
		}
		filter["mcp_org_ids"] = req.OrgID
	}
	if keyword := strings.TrimSpace(req.Keyword); keyword != "" {
		if len(keyword) > 256 || strings.ContainsRune(keyword, 0) {
			out.Code, out.Msg = 400, "搜索关键词无效"
			return out, nil
		}
		pattern := primitive.Regex{Pattern: regexp.QuoteMeta(keyword), Options: "i"}
		filter["$or"] = bson.A{bson.M{"name": pattern}, bson.M{"prefix": pattern}}
	}
	coll := s.UserTokenModel.Collection()
	total, err := coll.CountDocuments(ctx, filter)
	if err != nil {
		return out, nil
	}
	// A superadmin can see other owners' clients. Only the signed-in
	// account's active credentials count towards its issuance limit.
	used, err := s.UserTokenModel.CountByUserId(ctx, user.Id, user.SessionVersion)
	if err != nil {
		return out, nil
	}
	out.Used, out.Limit = used, model.MaxTokensPerUser
	page, size := max(1, req.Page), req.PageSize
	if size <= 0 {
		size = 20
	}
	size = min(size, 100)
	if total == 0 || int64(page-1) > (total-1)/int64(size) {
		out.Total, out.Code, out.Msg = total, 0, "success"
		return out, nil
	}
	opts := options.Find().SetProjection(clientProjection()).
		SetSkip(int64(page-1) * int64(size)).SetLimit(int64(size)).
		SetSort(bson.D{{Key: "create_time", Value: -1}, {Key: "_id", Value: -1}})
	cur, err := coll.Find(ctx, filter, opts)
	if err != nil {
		return out, nil
	}
	var rows []struct {
		model.TokenListRow `bson:",inline"`
		Revision           int64 `bson:"mcp_revision"`
	}
	if err := cur.All(ctx, &rows); err != nil {
		return out, nil
	}
	// Resolve only this page's names. Never retrieve account credentials.
	docs := make([]mcpClientDoc, len(rows))
	owners := make([]primitive.ObjectID, 0, len(rows))
	var orgIDs []primitive.ObjectID
	for i := range rows {
		d := rows[i].DisplayToken()
		docs[i] = mcpClientDoc{UserToken: *d, Revision: rows[i].Revision}
		owners = append(owners, d.UserId)
		for _, raw := range d.MCPOrgIDs {
			if id, err := primitive.ObjectIDFromHex(raw); err == nil && !id.IsZero() {
				orgIDs = append(orgIDs, id)
			}
		}
	}
	users, err := clientReferences(ctx, s.MongoDB.Collection(model.UserCollection), owners)
	if err != nil {
		return out, nil
	}
	orgs, err := clientReferences(ctx, s.MongoDB.Collection("organization"), orgIDs)
	if err != nil {
		return out, nil
	}
	services, err := clientServices(ctx, s, docs)
	if err != nil {
		return out, err
	}
	for _, doc := range docs {
		row := doc.client(user.Id, users[doc.UserId.Hex()], orgs)
		if profile {
			row.Legacy = !strings.HasPrefix(doc.Prefix, model.MCPKeyPrefix)
			prefix := model.MCPKeyPrefix
			if row.Legacy {
				prefix = model.PATPrefix
			}
			row.Unverified = !doc.AcceptsMCPKey(prefix)
			if !row.Unverified {
				row.MCPTools = doc.MCPGrant.Tools
				row.PlatformSummary = doc.MCPGrant.Platform
			}
		}
		service := services[doc.MCPServiceID]
		if service.Live != nil {
			row.ServiceName, row.ServiceActive = service.Live.Name, service.Active()
		}
		for i, org := range row.Organizations {
			outsideLive := doc.MCPServiceID != "" && (service.Live == nil || !slices.Contains(service.Live.OrgIDs, org.ID))
			outsideGrant := doc.MCPGrant != nil && doc.MCPGrant.LegacyOrgIDs != nil && !slices.Contains(doc.MCPGrant.LegacyOrgIDs, org.ID)
			row.Organizations[i].OutsideService = outsideLive || outsideGrant
		}
		out.List = append(out.List, row)
	}
	out.Total, out.Code, out.Msg = total, 0, "success"
	return out, nil
}

type clientReference struct {
	ID             primitive.ObjectID `bson:"_id"`
	Username       string             `bson:"username"`
	Name           string             `bson:"name"`
	Status         string             `bson:"status"`
	Role           string             `bson:"role"`
	SessionVersion int64              `bson:"session_version"`
}

func clientReferences(ctx context.Context, coll *mongo.Collection, ids []primitive.ObjectID) (map[string]clientReference, error) {
	refs := make(map[string]clientReference)
	if len(ids) == 0 {
		return refs, nil
	}
	cur, err := coll.Find(ctx, bson.M{"_id": bson.M{"$in": ids}},
		options.Find().SetProjection(bson.M{"username": 1, "name": 1, "status": 1, "role": 1, "session_version": 1}))
	if err != nil {
		return nil, err
	}
	var rows []clientReference
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		refs[row.ID.Hex()] = row
	}
	return refs, nil
}

func (d mcpClientDoc) client(actor primitive.ObjectID, ref clientReference, orgs map[string]clientReference) MCPClient {
	item := MCPClient{
		ServiceID: d.MCPServiceID,
		ID:        d.Id.Hex(), Name: tokenDisplayName(d.Name), Prefix: model.PATPrefixOf(d.Prefix), Status: d.Status,
		Owner: ref.Username, UserID: d.UserId.Hex(), CanEdit: actor == d.UserId, Revision: d.Revision,
		MCPOrgIDs: append([]string{}, d.MCPOrgIDs...), Organizations: []MCPClientOrganization{},
		LastUsedIP: d.LastUsedIP, CreateTime: d.CreateTime.Unix(),
	}
	owner := &model.User{Id: ref.ID, Role: ref.Role, Status: ref.Status, SessionVersion: ref.SessionVersion}
	if !d.MatchesOwner(owner) || !owner.IsSuperadmin() {
		item.Status, item.CanEdit = model.StatusDisable, false
	}
	if d.ExpiresAt != nil {
		item.ExpiresAt = d.ExpiresAt.Unix()
	}
	if d.LastUsedAt != nil {
		item.LastUsedAt = d.LastUsedAt.Unix()
	}
	for _, id := range d.MCPOrgIDs {
		ref, ok := orgs[id]
		if !ok {
			ref.Status = model.StatusDisable
		}
		item.Organizations = append(item.Organizations, MCPClientOrganization{ID: id, Name: ref.Name, Status: ref.Status})
	}
	return item
}

func validateMCPOrgs(ctx context.Context, s *svc.ServiceContext, raw []string) types.BaseResp {
	ids, err := model.MCPOrganizations(raw)
	if err != nil {
		return types.BaseResp{Code: 400, Msg: err.Error()}
	}
	n, err := s.OrganizationModel.Count(ctx, bson.M{"_id": bson.M{"$in": ids}, "status": model.StatusEnable})
	if err != nil {
		return types.BaseResp{Code: 500, Msg: "查询授权组织失败"}
	}
	if n != int64(len(ids)) {
		return types.BaseResp{Code: 400, Msg: "MCP 授权组织不可用"}
	}
	return types.BaseResp{}
}

// Password rotation has already committed. Finish revocation even if the
// browser closes its session, and keep passwords and token hashes out of audits.
func revokePasswordTokens(ctx context.Context, s *svc.ServiceContext, owner *model.User) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	clients, err := s.UserTokenModel.RevokeThroughVersion(cleanup, owner.Id, owner.SessionVersion)
	if err != nil {
		logx.Errorf("password token revocation failed: %T", err)
		return
	}
	actor := middleware.GetUserId(ctx)
	reason := "password.change"
	if actor != owner.Id.Hex() {
		reason = "password.reset"
	}
	for _, client := range clients {
		recordClientChange(ctx, s, model.MCPAudit{
			Action: "client.disable", Reason: reason, ActorId: actor, TokenId: client.Id.Hex(),
			ClientName: client.Name, OrgIDs: client.MCPOrgIDs, ServiceID: client.MCPServiceID,
		}, 0)
	}
}

func recordClientChange(ctx context.Context, s *svc.ServiceContext, event model.MCPAudit, code int) {
	event.IP = middleware.GetPeerIP(ctx)
	event.Outcome = "denied"
	if code == 0 {
		event.Outcome = "success"
	} else if code >= 500 {
		event.Outcome = "error"
	}
	model.RecordMCPAudit(ctx, s.MongoDB, event)
}

func UpdateMCPScope(ctx context.Context, s *svc.ServiceContext, user *model.User, req MCPClientChange) (types.BaseResp, error) {
	return changeMCPClient(ctx, s, user, req, "client.scope", nil), nil
}

func SetMCPStatus(ctx context.Context, s *svc.ServiceContext, user *model.User, req MCPClientChange) (types.BaseResp, error) {
	return changeMCPClient(ctx, s, user, req, clientStatusAction(req.Status), nil), nil
}

func clientStatusAction(status string) string {
	if status == model.StatusDisable {
		return "client.disable"
	}
	return "client.enable"
}

func readClientDoc(ctx context.Context, s *svc.ServiceContext, filter bson.M, status string) (*mcpClientDoc, error) {
	fields := clientProjection()
	// Damaged usage metadata must not block emergency revocation. Keep the
	// full grant and identity checks, including the observed revision.
	if status == model.StatusDisable {
		fields["last_used_ip"], fields["last_used_at"] = 0, 0
	}
	var doc mcpClientDoc
	err := s.UserTokenModel.Collection().FindOne(ctx, filter, options.FindOne().SetProjection(fields)).Decode(&doc)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	return &doc, err
}

// The profile handler passes its owner-filtered snapshot, including the observed
// revision. Both entry points use the same policy and atomic write.
func changeMCPClient(ctx context.Context, s *svc.ServiceContext, actor *model.User, req MCPClientChange, action string, doc *mcpClientDoc) (out types.BaseResp) {
	event := model.MCPAudit{Action: action, ActorId: middleware.GetUserId(ctx)}
	defer func() { recordClientChange(ctx, s, event, out.Code) }()
	id, err := primitive.ObjectIDFromHex(req.ID)
	if err != nil || id.IsZero() || id.Hex() != req.ID {
		return types.BaseResp{Code: 400, Msg: "客户端 ID 无效"}
	}
	event.TokenId = id.Hex()
	if !mcpAdmin(ctx, actor) {
		return types.BaseResp{Code: 403, Msg: "仅允许启用的内置管理员登录后管理客户端"}
	}
	if req.Revision == nil || *req.Revision < 0 || *req.Revision == math.MaxInt64 {
		return types.BaseResp{Code: 400, Msg: "请提供客户端版本"}
	}
	if action == "client.scope" {
		if req.Status != "" {
			return types.BaseResp{Code: 400, Msg: "请单独修改授权范围"}
		}
	} else if req.MCPOrgIDs != nil || (req.Status != model.StatusEnable && req.Status != model.StatusDisable) {
		return types.BaseResp{Code: 400, Msg: "请单独设置有效状态"}
	}
	if doc == nil {
		filter := LegacyMCPClientFilter(actor)
		filter["_id"] = id
		doc, err = readClientDoc(ctx, s, filter, req.Status)
		if err != nil {
			return types.BaseResp{Code: 500, Msg: "查询客户端失败"}
		}
	}
	if doc == nil || doc.Id != id || !slices.Equal(doc.Scopes, []string{model.MCPScope}) {
		return types.BaseResp{Code: 404, Msg: "客户端不存在"}
	}
	event.ClientName, event.OrgIDs, event.ServiceID = doc.Name, doc.MCPOrgIDs, doc.MCPServiceID
	if actor.Id != doc.UserId && (actor.Role != "superadmin" || action != "client.disable") {
		return types.BaseResp{Code: 403, Msg: "仅可停用他人的客户端"}
	}
	if action != "client.disable" && !doc.MatchesOwner(actor) {
		return types.BaseResp{Code: 403, Msg: "客户端授权已撤销，请重新签发"}
	}
	conflict := types.BaseResp{Code: 409, Msg: "客户端已被修改，请刷新后重试"}
	if doc.Revision != *req.Revision {
		return conflict
	}
	// Even unverified credentials can be disabled to release their quota.
	// Neither the profile nor a legacy route may revive a missing snapshot.
	if action != "client.disable" && !doc.MCPGrant.Valid() {
		return types.BaseResp{Code: 403, Msg: "凭据授权已失效，请重新签发"}
	}
	updates := bson.M{}
	if action == "client.scope" {
		if doc.MCPGrant.Version != model.LegacyMCPVersion ||
			len(model.IntersectMCP(req.MCPOrgIDs, doc.MCPGrant.LegacyOrgIDs)) != len(req.MCPOrgIDs) {
			return types.BaseResp{Code: 403, Msg: "组织范围超出原授权，请重新签发"}
		}
		event.OrgIDs = req.MCPOrgIDs
		updates["mcp_org_ids"] = req.MCPOrgIDs
	} else {
		updates["status"] = req.Status
	}
	if action == "client.enable" && doc.ExpiresAt != nil && !doc.ExpiresAt.After(time.Now()) {
		return types.BaseResp{Code: 400, Msg: "已过期的客户端不可启用"}
	}
	if action != "client.disable" {
		if check := validateMCPOrgs(ctx, s, event.OrgIDs); check.Code != 0 {
			return check
		}
		if check := validateServiceGrant(ctx, s, actor, doc.MCPServiceID, event.OrgIDs); check.Code != 0 {
			return check
		}
	}
	updates["update_time"] = time.Now()
	filter := doc.changeFilter(action)
	update := bson.M{"$set": updates, "$inc": bson.M{"mcp_revision": int64(1)}}
	var result *mongo.UpdateResult
	if action == "client.enable" && doc.Status != model.StatusEnable {
		result, err = s.UserTokenModel.EnableWithQuota(ctx, doc.UserId, doc.SessionVersion, filter, update)
		if errors.Is(err, model.ErrTokenQuota) {
			return types.BaseResp{Code: 400, Msg: tokenQuotaMessage()}
		}
	} else if action == "client.scope" || action == "client.enable" {
		coll := s.UserTokenModel.Collection()
		err = s.OrganizationModel.WithGrantReferences(ctx, event.OrgIDs, coll.Name(), doc.Id, func() error {
			var writeErr error
			result, writeErr = coll.UpdateOne(ctx, filter, update)
			return writeErr
		})
	} else {
		result, err = s.UserTokenModel.Collection().UpdateOne(ctx, filter, update)
	}
	if errors.Is(err, model.ErrGrantOrgUnavailable) {
		return types.BaseResp{Code: 409, Msg: "组织已变化，请重新核对授权"}
	}
	if err != nil {
		return types.BaseResp{Code: 500, Msg: "更新客户端失败"}
	}
	if result.MatchedCount == 0 {
		return conflict
	}
	return types.BaseResp{Code: 0, Msg: "success"}
}

func (d mcpClientDoc) changeFilter(action string) bson.M {
	filter := bson.M{
		"_id": d.Id, "user_id": d.UserId, "status": d.Status, "scopes": bson.A{model.MCPScope},
		"session_version": model.TokenVersionFilter(d.SessionVersion),
	}
	if d.Revision == 0 {
		filter["$or"] = bson.A{bson.M{"mcp_revision": 0}, bson.M{"mcp_revision": bson.M{"$exists": false}}}
	} else {
		filter["mcp_revision"] = d.Revision
	}
	if d.MCPGrant != nil {
		filter["mcp_grant.version"] = d.MCPGrant.Version
	} else {
		filter["mcp_grant"] = nil
	}
	if action == "client.enable" {
		filter["mcp_org_ids"] = d.MCPOrgIDs
		filter["expires_at"] = d.ExpiresAt
		if d.ExpiresAt != nil {
			filter["$expr"] = bson.M{"$gt": bson.A{"$expires_at", "$$NOW"}}
		}
	}
	return filter
}
