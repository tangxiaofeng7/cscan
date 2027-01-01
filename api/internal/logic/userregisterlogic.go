package logic

import (
	"context"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// UserRegisterLogic 公开注册逻辑
type UserRegisterLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUserRegisterLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UserRegisterLogic {
	return &UserRegisterLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Register 处理公开注册请求
func (l *UserRegisterLogic) Register(req *types.RegisterReq) (*types.RegisterResp, error) {
	username := model.TrimUsername(req.Username)
	if username == "" {
		return nil, xerr.NewParamError("用户名不能为空")
	}
	password := req.Password

	// 1. 密码强度校验
	if err := model.ValidatePasswordStrength(password); err != nil {
		return nil, xerr.NewParamError(err.Error())
	}

	// The public entry point and the status page must use the same decision.
	policy, err := registrationPolicy(l.ctx, l.svcCtx)
	if err != nil {
		return nil, xerr.NewServerError("注册配置读取失败，请稍后重试")
	}
	if !policy.first && !policy.Enabled {
		return nil, xerr.NewCodeErrorMsg(403, "注册功能未开放，请联系管理员")
	}

	existing, err := l.svcCtx.UserModel.UsernameTaken(l.ctx, username, primitive.NilObjectID)
	if err != nil {
		logx.Errorf("[Register] UsernameTaken failed: %T", err)
		return nil, xerr.NewServerError("注册失败，请稍后重试")
	}
	if existing {
		return nil, xerr.NewParamError("用户名已存在")
	}

	role, status := model.RoleUser, model.StatusEnable
	if policy.first {
		// Bootstrap can also run against a newly provisioned empty database.
		if err := model.EnsureUserIndexes(l.ctx, primaryDatabase(l.svcCtx)); err != nil {
			logx.Errorf("[Register] first deploy index failed: %T", err)
			return nil, xerr.NewServerError("注册失败，请稍后重试")
		}
		role = model.RoleSuperadmin
	} else if policy.RequireApproval {
		status = "pending"
	}

	userDoc := &model.User{
		Username:    username,
		Password:    password,
		Role:        role,
		Status:      status,
		FirstDeploy: policy.first,
	}
	if err := l.svcCtx.UserModel.Insert(l.ctx, userDoc); err != nil {
		if mongo.IsDuplicateKeyError(err) {
			if policy.first {
				return nil, xerr.NewCodeErrorMsg(409, "注册状态已变化，请刷新后重试")
			}
			return nil, xerr.NewParamError("用户名已存在")
		}
		logx.Errorf("[Register] Insert user failed: %T", err)
		return nil, xerr.NewServerError("注册失败，请稍后重试")
	}
	if policy.first {
		policy.markDeploymentCompleted(l.ctx, primaryDatabase(l.svcCtx))
	}

	msg := "注册成功"
	if status == "pending" {
		msg = "注册成功，请等待管理员审核"
	}
	return &types.RegisterResp{Code: 0, Msg: msg, Status: status}, nil
}
