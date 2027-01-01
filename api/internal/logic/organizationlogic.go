package logic

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// 组织列表也供普通用户和 PAT 使用。登记详情必须额外核对当前账号，防止旧 JWT 继续读取。
func canManageBusinessApps(ctx context.Context, users *model.UserModel) bool {
	uid, role := middleware.GetUserId(ctx), middleware.GetRole(ctx)
	if users == nil || middleware.GetTokenId(ctx) != "" || (role != model.RoleAdmin && role != model.RoleSuperadmin) {
		return false
	}
	id, err := primitive.ObjectIDFromHex(uid)
	if err != nil || id.IsZero() {
		return false
	}
	user, err := users.FindSessionByID(ctx, id)
	return err == nil && user != nil && user.Role == role && user.SessionVersion >= 0 && currentSelf(ctx, user)
}

// OrganizationListLogic 组织列表
type OrganizationListLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOrganizationListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OrganizationListLogic {
	return &OrganizationListLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OrganizationListLogic) OrganizationList(req *types.PageReq) (resp *types.OrganizationListResp, err error) {
	filter := bson.M{}
	if grant := middleware.TokenGrant(l.ctx); grant != nil {
		ids, err := model.GrantOrganizations(grant.OrgIDs)
		if err != nil {
			return &types.OrganizationListResp{Code: 403, Msg: "组织授权不可用"}, nil
		}
		filter["_id"], filter["status"] = bson.M{"$in": ids}, model.StatusEnable
	}

	if keyword := strings.TrimSpace(req.Keyword); keyword != "" {
		matches := bson.A{bson.M{"name": primitive.Regex{Pattern: regexp.QuoteMeta(keyword), Options: "i"}}}
		if oid, err := primitive.ObjectIDFromHex(keyword); err == nil {
			matches = append(matches, bson.M{"_id": oid})
		}
		filter["$or"] = matches
	}
	total, err := l.svcCtx.OrganizationModel.Count(l.ctx, filter)
	if err != nil {
		return &types.OrganizationListResp{Code: 500, Msg: "查询失败"}, nil
	}

	req.Page, req.PageSize = model.NormalizePage(req.Page, req.PageSize)
	includeApps := canManageBusinessApps(l.ctx, l.svcCtx.UserModel)
	orgs, err := l.svcCtx.OrganizationModel.FindDirectory(l.ctx, filter, req.Page, req.PageSize, includeApps)
	if err != nil {
		return &types.OrganizationListResp{Code: 500, Msg: "查询失败"}, nil
	}

	// A session can be revoked while the page is being read.
	includeApps = includeApps && canManageBusinessApps(l.ctx, l.svcCtx.UserModel)
	list := make([]types.Organization, 0, len(orgs))
	for _, o := range orgs {
		item := types.Organization{
			Revision:    o.EditRevision(),
			Id:          o.Id.Hex(),
			Name:        o.Name,
			Description: o.Description,
			Status:      o.Status,
			CreateTime:  o.CreateTime.Local().Format("2006-01-02 15:04:05"),
		}
		if includeApps {
			if o.BusinessApps == nil {
				o.BusinessApps = []string{}
			}
			item.BusinessApps = &o.BusinessApps
		}
		list = append(list, item)
	}

	return &types.OrganizationListResp{
		Code:  0,
		Msg:   "success",
		Total: int(total),
		List:  list,
	}, nil
}

// Ownership 核对所有记录中的归属冲突，只允许当前登录的内置管理员手动查询。
func (l *OrganizationListLogic) Ownership(req *types.OrganizationOwnershipReq) *types.OrganizationOwnershipResp {
	if !canManageBusinessApps(l.ctx, l.svcCtx.UserModel) {
		return &types.OrganizationOwnershipResp{Code: 403, Msg: "仅允许内置管理员登录后核对归属"}
	}
	oid, err := primitive.ObjectIDFromHex(req.Id)
	if err != nil || oid.IsZero() || oid.Hex() != req.Id {
		return &types.OrganizationOwnershipResp{Code: 400, Msg: "组织 ID 无效"}
	}
	ctx, cancel := context.WithTimeout(l.ctx, 15*time.Second)
	defer cancel()
	org, err := l.svcCtx.OrganizationModel.FindById(ctx, req.Id)
	if err != nil {
		return &types.OrganizationOwnershipResp{Code: 500, Msg: "查询组织失败"}
	}
	if org == nil {
		return &types.OrganizationOwnershipResp{Code: 404, Msg: "组织不存在"}
	}
	if req.ReferencesOnly {
		refs, err := l.svcCtx.OrganizationModel.ReferenceCounts(ctx, org)
		if errors.Is(err, model.ErrOrganizationPending) {
			conflict := orgPendingConflict()
			return &types.OrganizationOwnershipResp{Code: conflict.Code, Msg: conflict.Msg, Reason: conflict.Reason}
		}
		if err != nil {
			return &types.OrganizationOwnershipResp{Code: 500, Msg: "无法核对组织引用"}
		}
		return &types.OrganizationOwnershipResp{Id: org.Id.Hex(), Name: org.Name, Revision: org.EditRevision(), References: refs}
	}
	counts, err := l.svcCtx.GetAssetModel().OrganizationOwnershipCounts(ctx, org)
	if err != nil {
		l.Logger.Errorf("核对组织归属失败: %T", err)
		return &types.OrganizationOwnershipResp{Code: 500, Msg: "核对组织归属失败"}
	}
	return &types.OrganizationOwnershipResp{
		Id: org.Id.Hex(), Name: org.Name, Status: org.Status, BusinessApps: len(org.BusinessApps),
		Addresses: counts.Addresses, Assigned: counts.Assigned, Conflicting: counts.Conflicting, Incomplete: counts.Incomplete,
	}
}

// OrganizationSaveLogic 保存组织
type OrganizationSaveLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOrganizationSaveLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OrganizationSaveLogic {
	return &OrganizationSaveLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// validateOrgName 组织名称白名单校验（修复存储型 XSS / 空名 / 超长名）
// 仅允许：Unicode 字母、数字、空格，以及有限标点 _ - . / @ ( ) （ ） 。
// 其余字符（含 < > " ' ; \ 等）一律拒绝，从根本上杜绝脚本注入。
func validateOrgName(name string) (string, error) {
	trimmed := strings.TrimSpace(norm.NFKC.String(name))
	if trimmed == "" {
		return "", errors.New("组织名称不能为空")
	}
	if len([]rune(trimmed)) > 64 {
		return "", errors.New("组织名称长度不能超过 64 个字符")
	}
	for _, r := range trimmed {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			continue
		}
		switch r {
		case ' ', '_', '-', '.', '/', '@', '(', ')', '（', '）':
			continue
		}
		return "", fmt.Errorf("组织名称不支持字符 %q，请移除后重试", r)
	}
	return strings.Join(strings.Fields(trimmed), " "), nil
}

// 应用只在本组织内去重。保留显示大小写，匹配时统一全半角、空白和大小写。
func normalizeBusinessApps(raw []string) ([]string, error) {
	if raw == nil {
		return nil, nil
	}
	if len(raw) > 100 {
		return nil, errors.New("每个组织最多登记 100 个业务应用")
	}
	names := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	fold := cases.Fold()
	for i, value := range raw {
		if strings.ContainsAny(value, "\r\n") {
			return nil, fmt.Errorf("第 %d 个业务应用名称不能包含换行", i+1)
		}
		name := strings.Join(strings.Fields(norm.NFKC.String(value)), " ")
		if name == "" || len([]rune(name)) > 64 {
			return nil, fmt.Errorf("第 %d 个业务应用名称长度应为 1 到 64 个字符", i+1)
		}
		for _, r := range name {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) && !strings.ContainsRune(" -_()+&", r) {
				return nil, fmt.Errorf("第 %d 个业务应用名称含不支持的字符，请填写应用显示名称", i+1)
			}
		}
		key := fold.String(name)
		if seen[key] {
			return nil, fmt.Errorf("第 %d 个业务应用名称重复", i+1)
		}
		seen[key] = true
		names = append(names, name)
	}
	return names, nil
}

func orgRevisionConflict() *types.OrganizationWriteResp {
	return &types.OrganizationWriteResp{Code: 409, Reason: "ORG_REVISION_CONFLICT", Msg: "组织已更新，请重新读取后核对修改"}
}

func orgPendingConflict() *types.OrganizationWriteResp {
	return &types.OrganizationWriteResp{Code: 409, Reason: "ORG_PENDING_WRITES", Msg: "组织仍有写入待确认，请稍后刷新，持续未完成时请管理员核对"}
}

func validOrgStatus(status string) bool {
	return status == model.StatusEnable || status == model.StatusDisable
}

func currentOrg(ctx context.Context, find func(context.Context, string) (*model.Organization, error), id, revision string) (*model.Organization, *types.OrganizationWriteResp) {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil || oid.IsZero() || oid.Hex() != id {
		return nil, &types.OrganizationWriteResp{Code: 400, Msg: "组织编号无效"}
	}
	org, err := find(ctx, id)
	if err != nil {
		return nil, &types.OrganizationWriteResp{Code: 500, Msg: "无法读取组织"}
	}
	if org == nil {
		return nil, &types.OrganizationWriteResp{Code: 404, Msg: "组织已不存在，请刷新列表"}
	}
	if org.EditRevision() != revision {
		return nil, orgRevisionConflict()
	}
	return org, nil
}

func duplicateOrgName() *types.OrganizationWriteResp {
	return &types.OrganizationWriteResp{Code: 409, Reason: "ORG_NAME_CONFLICT", Msg: "该组织名称已存在，请使用其他名称"}
}

func (l *OrganizationSaveLogic) OrganizationSave(req *types.OrganizationSaveReq) (resp *types.OrganizationWriteResp, err error) {
	if req.Id == "" && req.Revision != "" {
		return &types.OrganizationWriteResp{Code: 400, Msg: "修改组织时必须提供组织编号"}, nil
	}
	if req.Status != "" && !validOrgStatus(req.Status) {
		return &types.OrganizationWriteResp{Code: 400, Msg: "组织状态无效"}, nil
	}
	if req.BusinessApps != nil && !canManageBusinessApps(l.ctx, l.svcCtx.UserModel) {
		return &types.OrganizationWriteResp{Code: 403, Msg: "业务应用仅允许内置管理员登录后登记"}, nil
	}
	apps, err := normalizeBusinessApps(req.BusinessApps)
	if err != nil {
		return &types.OrganizationWriteResp{Code: 400, Msg: err.Error()}, nil
	}
	var existing *model.Organization
	var except primitive.ObjectID
	if req.Id != "" {
		var failure *types.OrganizationWriteResp
		existing, failure = currentOrg(l.ctx, l.svcCtx.OrganizationModel.FindById, req.Id, req.Revision)
		if failure != nil {
			return failure, nil
		}
		except = existing.Id
	}
	// A description or status edit must not rewrite an unchanged legacy
	// name. Every explicit rename, including spelling-only changes, is checked.
	renamed := existing == nil || req.Name != existing.Name
	var validName, key string
	if renamed {
		validName, err = validateOrgName(req.Name)
		if err != nil {
			return &types.OrganizationWriteResp{Code: 400, Msg: err.Error()}, nil
		}
		key = model.OrganizationNameKey(validName)
		used, err := l.svcCtx.OrganizationModel.NameInUse(l.ctx, key, except)
		if err != nil {
			return &types.OrganizationWriteResp{Code: 500, Msg: "无法核对组织名称"}, nil
		}
		if used {
			return duplicateOrgName(), nil
		}
	}
	if existing != nil {
		update := bson.M{}
		if req.Description != nil {
			update["description"] = *req.Description
		}
		if renamed {
			update["name"] = validName
			update["name_key"] = key
		}
		if req.Status != "" {
			update["status"] = req.Status
		}
		if apps != nil {
			update["business_apps"] = apps
		}
		err = l.svcCtx.OrganizationModel.UpdateVersion(l.ctx, existing, update)
	} else {
		org := &model.Organization{Name: validName, NameKey: key, BusinessApps: apps, Status: req.Status, Revision: primitive.NewObjectID().Hex()}
		if req.Description != nil {
			org.Description = *req.Description
		}
		err = l.svcCtx.OrganizationModel.Insert(l.ctx, org)
	}
	if mongo.IsDuplicateKeyError(err) {
		return duplicateOrgName(), nil
	}
	if errors.Is(err, model.ErrOrganizationPending) {
		return orgPendingConflict(), nil
	}
	if errors.Is(err, mongo.ErrNoDocuments) {
		return orgRevisionConflict(), nil
	}
	if err != nil {
		return &types.OrganizationWriteResp{Code: 500, Msg: "保存组织失败"}, nil
	}
	return &types.OrganizationWriteResp{Code: 0, Msg: "保存成功"}, nil
}

// OrganizationDeleteLogic 删除组织
type OrganizationDeleteLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOrganizationDeleteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OrganizationDeleteLogic {
	return &OrganizationDeleteLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OrganizationDeleteLogic) OrganizationDelete(req *types.OrganizationDeleteReq) (resp *types.OrganizationWriteResp, err error) {
	org, failure := currentOrg(l.ctx, l.svcCtx.OrganizationModel.FindById, req.Id, req.Revision)
	if failure != nil {
		return failure, nil
	}
	if req.ConfirmName != org.Name {
		return &types.OrganizationWriteResp{Code: 400, Msg: "请核对要删除的组织名称"}, nil
	}
	if len(org.BusinessApps) > 0 && !canManageBusinessApps(l.ctx, l.svcCtx.UserModel) {
		return &types.OrganizationWriteResp{Code: 403, Msg: "无权删除该组织"}, nil
	}
	// 删除前重新核对。读取失败时不得把引用数当成零。
	refs, err := l.svcCtx.OrganizationModel.ReferenceCounts(l.ctx, org)
	if errors.Is(err, model.ErrOrganizationPending) {
		return orgPendingConflict(), nil
	}
	if err != nil {
		return &types.OrganizationWriteResp{Code: 500, Msg: "无法核对组织引用，未删除"}, nil
	}
	if refs["pending"] > 0 {
		return orgPendingConflict(), nil
	}
	for _, count := range refs {
		if count > 0 {
			return &types.OrganizationWriteResp{Code: 409, Reason: "ORG_IN_USE", Msg: "组织仍有关联记录，请先解除或转移引用"}, nil
		}
	}
	deleted, err := l.svcCtx.OrganizationModel.DeleteUnusedVersion(l.ctx, org)
	if err != nil {
		return &types.OrganizationWriteResp{Code: 500, Msg: "删除失败"}, nil
	}
	if !deleted {
		return orgRevisionConflict(), nil
	}
	return &types.OrganizationWriteResp{Code: 0, Msg: "删除成功"}, nil
}

// OrganizationUpdateStatusLogic 更新组织状态
type OrganizationUpdateStatusLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOrganizationUpdateStatusLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OrganizationUpdateStatusLogic {
	return &OrganizationUpdateStatusLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *OrganizationUpdateStatusLogic) OrganizationUpdateStatus(req *types.OrganizationUpdateStatusReq) (resp *types.OrganizationWriteResp, err error) {
	if !validOrgStatus(req.Status) {
		return &types.OrganizationWriteResp{Code: 400, Msg: "组织状态无效"}, nil
	}
	find := l.svcCtx.OrganizationModel.FindById
	if req.Status == model.StatusDisable {
		find = l.svcCtx.OrganizationModel.FindForDisable
	}
	org, failure := currentOrg(l.ctx, find, req.Id, req.Revision)
	if failure != nil {
		return failure, nil
	}
	err = l.svcCtx.OrganizationModel.UpdateVersion(l.ctx, org, bson.M{"status": req.Status})
	if errors.Is(err, model.ErrOrganizationPending) {
		return orgPendingConflict(), nil
	}
	if errors.Is(err, mongo.ErrNoDocuments) {
		return orgRevisionConflict(), nil
	}
	if err != nil {
		return &types.OrganizationWriteResp{Code: 500, Msg: "更新状态失败"}, nil
	}
	return &types.OrganizationWriteResp{Code: 0, Msg: "状态更新成功"}, nil
}
