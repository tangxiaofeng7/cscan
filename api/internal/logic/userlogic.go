package logic

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

func validUserStatus(status string) bool {
	return status == model.StatusEnable || status == model.StatusDisable || status == "pending"
}

func validAccountID(id string) bool {
	oid, err := primitive.ObjectIDFromHex(id)
	return err == nil && !oid.IsZero()
}

func userChanged() *types.BaseResp {
	return &types.BaseResp{Code: 409, Msg: "账号已变更，请刷新后重试"}
}

// 只使用目录公开字段与独立的写入标记。旧账号没有标记时也可检测资料变更。
func accountRevision(u *model.User) string {
	fields, _ := json.Marshal([...]string{u.Id.Hex(), u.Username, u.EffectiveRole(), u.Status, u.Avatar, u.EditRevision})
	return fmt.Sprintf("%x", sha256.Sum256(fields))
}

type UserListLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUserListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UserListLogic {
	return &UserListLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UserListLogic) UserList(req *types.UserListReq) (resp *types.UserListResp, err error) {
	// Admin protection: 仅管理员可访问用户列表
	currentRole := middleware.GetRole(l.ctx)
	if !l.svcCtx.IsAdminRole(l.ctx, currentRole) {
		return &types.UserListResp{Code: 403, Msg: "无权限访问"}, nil
	}

	filter := bson.M{}
	if req.Role == model.RoleUser {
		// 与旧账号在列表中的默认角色一致。
		filter["role"] = bson.M{"$in": bson.A{model.RoleUser, "", nil}}
	} else if req.Role != "" {
		filter["role"] = req.Role
	}
	if req.Search != "" {
		search := bson.M{"$regex": regexp.QuoteMeta(req.Search), "$options": "i"}
		filter["$or"] = []bson.M{
			{"username": search},
			{"role": search},
		}
	}

	total, err := l.svcCtx.UserModel.Count(l.ctx, filter)
	if err != nil {
		logx.Errorf("查询用户数量失败: %T", err)
		return nil, fmt.Errorf("查询用户数量失败: %w", err)
	}

	req.Page, req.PageSize = model.NormalizePage(req.Page, req.PageSize)
	users, err := l.svcCtx.UserModel.Find(l.ctx, filter, req.Page, req.PageSize)
	if err != nil {
		logx.Errorf("查询用户列表失败: %T", err)
		return nil, fmt.Errorf("查询用户列表失败: %w", err)
	}

	list := make([]types.UserInfo, 0, len(users))
	for _, u := range users {
		list = append(list, types.UserInfo{
			Id:       u.Id.Hex(),
			Revision: accountRevision(&u),
			Username: u.Username,
			Role:     u.EffectiveRole(),
			Status:   u.Status,
			Avatar:   u.Avatar,
		})
	}

	return &types.UserListResp{
		Code:  0,
		Msg:   "success",
		Total: int(total),
		List:  list,
	}, nil
}

// UserCreateLogic 创建用户逻辑
type UserCreateLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUserCreateLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UserCreateLogic {
	return &UserCreateLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UserCreateLogic) UserCreate(req *types.UserCreateReq) (resp *types.BaseResp, err error) {
	username := model.TrimUsername(req.Username)
	if username == "" || !validUserStatus(req.Status) {
		return &types.BaseResp{Code: 400, Msg: "用户名不能为空且状态必须有效"}, nil
	}
	if req.Avatar != "" && !validAvatar(req.Avatar) {
		return &types.BaseResp{Code: 400, Msg: "头像地址无效"}, nil
	}
	role := req.Role
	if role == "" {
		role = model.RoleUser
	}
	next, refusal := checkAccountChange(l.ctx, l.svcCtx, nil, role)
	if refusal != nil {
		return refusal, nil
	}
	if role == model.RoleAdmin && req.Status != model.StatusEnable {
		return &types.BaseResp{Code: 400, Msg: "仅启用状态的账号可被分配管理员角色"}, nil
	}
	// 验证密码强度
	if err := model.ValidatePasswordStrength(req.Password); err != nil {
		return &types.BaseResp{Code: 400, Msg: err.Error()}, nil
	}

	// 检查用户名是否已存在
	exists, err := l.svcCtx.UserModel.UsernameTaken(l.ctx, username, primitive.NilObjectID)
	if err != nil {
		logx.Errorf("查询用户失败: %T", err)
		return &types.BaseResp{Code: 500, Msg: "系统错误"}, nil
	}
	if exists {
		return &types.BaseResp{Code: 400, Msg: "用户名已存在"}, nil
	}

	user := &model.User{
		Id:       primitive.NewObjectID(),
		Username: username,
		Password: req.Password, // 在model层会自动bcrypt加密
		Role:     role,
		Status:   req.Status,
		Avatar:   req.Avatar,
	}

	err = writeAssignedAccount(l.ctx, l.svcCtx.RoleModel, next, user.Id, func() error {
		return l.svcCtx.UserModel.Insert(l.ctx, user)
	})
	if errors.Is(err, mongo.ErrNoDocuments) {
		return roleEditConflict(), nil
	}
	if err != nil {
		logx.Errorf("创建用户失败: %T", err)
		return &types.BaseResp{Code: 500, Msg: "创建用户失败"}, nil
	}

	return &types.BaseResp{Code: 0, Msg: "创建成功"}, nil
}

// UserUpdateLogic 更新用户逻辑
type UserUpdateLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUserUpdateLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UserUpdateLogic {
	return &UserUpdateLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UserUpdateLogic) UserUpdate(req *types.UserUpdateReq) (resp *types.BaseResp, err error) {
	if !validAccountID(req.Id) {
		return &types.BaseResp{Code: 400, Msg: "无效的用户ID"}, nil
	}
	username := model.TrimUsername(req.Username)
	if username == "" || !validUserStatus(req.Status) {
		return &types.BaseResp{Code: 400, Msg: "用户名不能为空且状态必须有效"}, nil
	}
	// 检查用户是否存在
	user, err := l.svcCtx.UserModel.FindById(l.ctx, req.Id)
	if err != nil {
		logx.Errorf("查询用户失败: %T", err)
		return &types.BaseResp{Code: 500, Msg: "系统错误"}, nil
	}
	if user == nil {
		return &types.BaseResp{Code: 404, Msg: "用户不存在"}, nil
	}

	next, refusal := checkAccountChange(l.ctx, l.svcCtx, user, req.Role)
	if refusal != nil {
		return refusal, nil
	}
	if req.Revision != "" && req.Revision != accountRevision(user) {
		return userChanged(), nil
	}
	if req.Role == model.RoleAdmin && user.EffectiveRole() != model.RoleAdmin && req.Status != model.StatusEnable {
		return &types.BaseResp{Code: 400, Msg: "仅启用状态的账号可被分配管理员角色"}, nil
	}
	if req.Avatar != nil && *req.Avatar != user.Avatar && *req.Avatar != "" && !validAvatar(*req.Avatar) {
		return &types.BaseResp{Code: 400, Msg: "头像地址无效"}, nil
	}
	if user.IsSuperadmin() && req.Status != user.Status {
		return &types.BaseResp{Code: 400, Msg: "管理员账号状态不允许修改"}, nil
	}
	// superadmin 账号角色受保护：禁止降级
	if user.IsSuperadmin() && req.Role != "" && req.Role != user.Role {
		return &types.BaseResp{Code: 400, Msg: "管理员账号角色不允许修改"}, nil
	}

	// 如果修改用户名，检查是否重复
	if username != user.Username {
		exists, err := l.svcCtx.UserModel.UsernameTaken(l.ctx, username, user.Id)
		if err != nil {
			logx.Errorf("查询用户失败: %T", err)
			return &types.BaseResp{Code: 500, Msg: "系统错误"}, nil
		}
		if exists {
			return &types.BaseResp{Code: 400, Msg: "用户名已存在"}, nil
		}
	}

	// 更新用户信息
	updateData := bson.M{
		"username": username,
		"status":   req.Status,
	}
	if req.Avatar != nil {
		updateData["avatar"] = *req.Avatar
	}
	if req.Role != "" && req.Role != user.EffectiveRole() {
		updateData["role"] = req.Role
	}

	err = writeAssignedAccount(l.ctx, l.svcCtx.RoleModel, next, user.Id, func() error {
		return l.svcCtx.UserModel.UpdateAccount(l.ctx, user, updateData)
	})
	if errors.Is(err, mongo.ErrNoDocuments) {
		return userChanged(), nil
	}
	if err != nil {
		logx.Errorf("更新用户失败: %T", err)
		return &types.BaseResp{Code: 500, Msg: "更新用户失败"}, nil
	}

	return &types.BaseResp{Code: 0, Msg: "更新成功"}, nil
}

// UserDeleteLogic 删除用户逻辑
type UserDeleteLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUserDeleteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UserDeleteLogic {
	return &UserDeleteLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UserDeleteLogic) UserDelete(req *types.UserDeleteReq) (resp *types.BaseResp, err error) {
	actor, err := primitive.ObjectIDFromHex(middleware.GetUserId(l.ctx))
	if err != nil || actor.IsZero() {
		return &types.BaseResp{Code: 401, Msg: "未认证"}, nil
	}
	if !validAccountID(req.Id) {
		return &types.BaseResp{Code: 400, Msg: "无效的用户ID"}, nil
	}
	// 检查用户是否存在
	user, err := l.svcCtx.UserModel.FindById(l.ctx, req.Id)
	if err != nil {
		logx.Errorf("查询用户失败: %T", err)
		return &types.BaseResp{Code: 500, Msg: "系统错误"}, nil
	}
	if user == nil {
		return &types.BaseResp{Code: 404, Msg: "用户不存在"}, nil
	}

	if user.Id == actor {
		return &types.BaseResp{Code: 400, Msg: "不能删除当前账号"}, nil
	}
	if refusal := accountChangeDenied(l.ctx, l.svcCtx, user, ""); refusal != nil {
		return refusal, nil
	}
	if user.Username == "admin" {
		return &types.BaseResp{Code: 400, Msg: "admin 账号不允许删除"}, nil
	}
	if req.Revision != "" && req.Revision != accountRevision(user) {
		return userChanged(), nil
	}
	err = l.svcCtx.UserModel.DeleteAccount(l.ctx, user)
	if errors.Is(err, model.ErrLastAdministrator) {
		return &types.BaseResp{Code: 400, Msg: "不能删除最后一位有效管理员"}, nil
	}
	if errors.Is(err, mongo.ErrNoDocuments) {
		return userChanged(), nil
	}
	if err != nil {
		logx.Errorf("删除用户失败: %T", err)
		return &types.BaseResp{Code: 500, Msg: "删除用户失败"}, nil
	}

	return &types.BaseResp{Code: 0, Msg: "删除成功"}, nil
}

// UserResetPasswordLogic 重置密码逻辑
type UserResetPasswordLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUserResetPasswordLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UserResetPasswordLogic {
	return &UserResetPasswordLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UserResetPasswordLogic) UserResetPassword(req *types.UserResetPasswordReq) (resp *types.BaseResp, err error) {
	currentUserId := middleware.GetUserId(l.ctx)
	if currentUserId == "" {
		return &types.BaseResp{Code: 401, Msg: "未认证"}, nil
	}
	// 仅空目标表示修改本人。权限变化或查询失败时不能把他人重置请求改写为本人操作。
	if req.Id == "" {
		req.Id = currentUserId
	}

	if !validAccountID(req.Id) {
		return &types.BaseResp{Code: 400, Msg: "无效的用户ID"}, nil
	}
	// 验证新密码强度
	if err := model.ValidatePasswordStrength(req.NewPassword); err != nil {
		return &types.BaseResp{Code: 400, Msg: err.Error()}, nil
	}

	// 检查目标用户是否存在
	user, err := l.svcCtx.UserModel.FindById(l.ctx, req.Id)
	if err != nil {
		logx.Errorf("查询用户失败: %T", err)
		return &types.BaseResp{Code: 500, Msg: "系统错误"}, nil
	}
	if user == nil {
		return &types.BaseResp{Code: 404, Msg: "用户不存在"}, nil
	}

	// 管理员重置其他用户密码时，跳过原密码校验（管理员不知道目标用户的旧密码）
	// 管理员重置自己密码、或普通用户修改自己密码时，仍需验证原密码
	isResetSelf := user.Id.Hex() == currentUserId
	if !isResetSelf {
		if refusal := accountChangeDenied(l.ctx, l.svcCtx, user, ""); refusal != nil {
			return refusal, nil
		}
	}
	if isResetSelf {
		if !currentSelf(l.ctx, user) {
			return userChanged(), nil
		}
		if req.OldPassword == "" {
			return &types.BaseResp{Code: 400, Msg: "请输入原密码"}, nil
		}
		if !model.CheckPassword(req.OldPassword, user.Password) {
			return &types.BaseResp{Code: 400, Msg: "原密码错误"}, nil
		}
		if req.OldPassword == req.NewPassword {
			return &types.BaseResp{Code: 400, Msg: "新密码不能与原密码相同"}, nil
		}
	}

	// 重置密码
	if req.Revision != "" && req.Revision != accountRevision(user) {
		return userChanged(), nil
	}
	err = l.svcCtx.UserModel.UpdatePassword(l.ctx, user, req.NewPassword)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return userChanged(), nil
	}
	if err != nil {
		logx.Errorf("重置密码失败: %T", err)
		return &types.BaseResp{Code: 500, Msg: "重置密码失败"}, nil
	}

	// 只标记改密前的令牌，避免误伤重新登录后创建的新令牌。
	revokePasswordTokens(l.ctx, l.svcCtx, user)

	return &types.BaseResp{Code: 0, Msg: "密码重置成功"}, nil
}

// ScanConfigLogic 扫描配置逻辑
type ScanConfigLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewScanConfigLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ScanConfigLogic {
	return &ScanConfigLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ScanConfigLogic) SaveScanConfig(r *http.Request, req *types.SaveScanConfigReq) (*types.SaveScanConfigResp, error) {
	// 从请求上下文获取用户ID
	userId := middleware.GetUserId(r.Context())
	if userId == "" {
		return &types.SaveScanConfigResp{Code: xerr.Unauthorized, Msg: "未登录"}, nil
	}

	revision, err := l.svcCtx.UserModel.UpdateScanConfig(l.ctx, userId, middleware.GetSessionVersion(r.Context()), req.Config, req.Revision)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return &types.SaveScanConfigResp{Code: 409, Msg: "账号或个人配置已变更，请重新读取"}, nil
	}
	if err != nil {
		logx.Errorf("[User] 保存个人配置失败: %T", err)
		return &types.SaveScanConfigResp{Code: xerr.ServerError, Msg: "保存失败"}, nil
	}

	return &types.SaveScanConfigResp{Code: xerr.OK, Msg: "保存成功", Revision: revision}, nil
}

func (l *ScanConfigLogic) GetScanConfig(r *http.Request) (resp *types.GetScanConfigResp, err error) {
	// 从请求上下文获取用户ID
	userId := middleware.GetUserId(r.Context())
	if userId == "" {
		return &types.GetScanConfigResp{Code: 401, Msg: "未登录"}, nil
	}

	config, revision, err := l.svcCtx.UserModel.GetScanConfig(l.ctx, userId, middleware.GetSessionVersion(r.Context()))
	if errors.Is(err, mongo.ErrNoDocuments) {
		return &types.GetScanConfigResp{Code: 401, Msg: "登录已失效，请重新登录"}, nil
	}
	if err != nil {
		logx.Errorf("获取扫描配置失败: %T", err)
		return &types.GetScanConfigResp{Code: 500, Msg: "获取失败"}, nil
	}

	return &types.GetScanConfigResp{Code: xerr.OK, Msg: "success", Config: config, Revision: revision}, nil
}
