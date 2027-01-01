package logic

import (
	"context"
	"strings"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
)

const themeConfigKey = "theme_config"

// ThemeConfigGetLogic 获取主题配置
type ThemeConfigGetLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewThemeConfigGetLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ThemeConfigGetLogic {
	return &ThemeConfigGetLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ThemeConfigGetLogic) ThemeConfigGet() (*types.ThemeConfigResp, error) {
	setting, err := loadManagedSetting(l.ctx, l.svcCtx, themeConfigKey)
	if err != nil {
		return &types.ThemeConfigResp{Code: 500, Msg: "读取主题配置失败"}, nil
	}

	return &types.ThemeConfigResp{
		Code:   0,
		Msg:    "success",
		Config: &setting.theme,
	}, nil
}

// ThemeConfigSaveLogic 保存主题配置
type ThemeConfigSaveLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewThemeConfigSaveLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ThemeConfigSaveLogic {
	return &ThemeConfigSaveLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func validSharedTheme(theme, style string) bool {
	if theme != "light" && theme != "dark" && theme != "system" {
		return false
	}
	switch style {
	case "", "classic", "console", "fantastic":
		return true
	}
	// The current client stores a small JSON palette. Bound the shared payload
	// while allowing future palette keys without a coordinated API release.
	raw, ok := strings.CutPrefix(style, "fantastic:")
	return ok && len(raw) <= 4096 && !model.RestrictedConfig(raw)
}

func (l *ThemeConfigSaveLogic) ThemeConfigSave(req *types.ThemeConfigSaveReq) (*types.ThemeConfigResp, error) {
	if !validSharedTheme(req.Theme, req.ThemeStyle) {
		return &types.ThemeConfigResp{Code: 400, Msg: "主题或界面款式无效"}, nil
	}

	config := types.ThemeConfig{
		Theme:      req.Theme,
		ThemeStyle: req.ThemeStyle,
		UpdateTime: time.Now().Format("2006-01-02 15:04:05"),
	}

	_, code := saveManagedSetting(l.ctx, l.svcCtx, themeConfigKey, "", config)
	if code == 409 {
		return &types.ThemeConfigResp{Code: 409, Msg: "主题配置已变化，请重新加载"}, nil
	}
	if code != 0 {
		return &types.ThemeConfigResp{
			Code: 500,
			Msg:  "保存主题配置失败",
		}, nil
	}

	return &types.ThemeConfigResp{
		Code:   0,
		Msg:    "保存成功",
		Config: &config,
	}, nil
}
