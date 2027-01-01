package logic

import (
	"context"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
)

const registrationConfigKey = "registration_config"

// 仅未配置时使用默认值。数据库不可用或旧记录不完整时，不得把默认值当作已保存状态。
func loadRegistrationConfig(ctx context.Context, svcCtx *svc.ServiceContext) (types.RegistrationConfig, bool, error) {
	setting, err := loadManagedSetting(ctx, svcCtx, registrationConfigKey)
	return setting.registration, setting.revision != settingAbsent && err == nil, err
}

// RegistrationConfigGetLogic 获取注册配置
type RegistrationConfigGetLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRegistrationConfigGetLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RegistrationConfigGetLogic {
	return &RegistrationConfigGetLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *RegistrationConfigGetLogic) Get() (*types.RegistrationConfigResp, error) {
	setting, err := loadManagedSetting(l.ctx, l.svcCtx, registrationConfigKey)
	if err != nil {
		return &types.RegistrationConfigResp{Code: 500, Msg: "注册配置读取失败"}, nil
	}

	return &types.RegistrationConfigResp{
		Code:       0,
		Msg:        "success",
		Configured: setting.revision != settingAbsent,
		Revision:   setting.revision,
		Config:     &setting.registration,
	}, nil
}

// RegistrationConfigSaveLogic 保存注册配置
type RegistrationConfigSaveLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewRegistrationConfigSaveLogic(ctx context.Context, svcCtx *svc.ServiceContext) *RegistrationConfigSaveLogic {
	return &RegistrationConfigSaveLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *RegistrationConfigSaveLogic) Save(req *types.RegistrationConfigSaveReq) (*types.RegistrationConfigResp, error) {
	config := types.RegistrationConfig{
		Enabled:         req.Enabled,
		RequireApproval: req.RequireApproval,
		UpdateTime:      time.Now().Format("2006-01-02 15:04:05"),
	}

	revision, code := saveManagedSetting(l.ctx, l.svcCtx, registrationConfigKey, req.Revision, config)
	if code == 409 {
		return &types.RegistrationConfigResp{Code: 409, Msg: "注册配置已变化，请重新加载"}, nil
	}
	if code != 0 {
		return &types.RegistrationConfigResp{Code: code, Msg: "保存注册配置失败"}, nil
	}
	return &types.RegistrationConfigResp{
		Code:       0,
		Msg:        "保存成功",
		Configured: true,
		Revision:   revision,
		Config:     &config,
	}, nil
}
