package logic

import (
	"context"
	"strings"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/response"
	"cscan/pkg/utils"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
)

// BlacklistLogic 黑名单逻辑
type BlacklistLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

// NewBlacklistLogic 创建黑名单逻辑
func NewBlacklistLogic(ctx context.Context, svcCtx *svc.ServiceContext) *BlacklistLogic {
	return &BlacklistLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// GetBlacklistConfig 获取黑名单配置
func (l *BlacklistLogic) GetBlacklistConfig() (*types.BlacklistConfigResp, error) {
	blacklistModel := model.NewBlacklistConfigModel(l.svcCtx.MongoDB)
	doc, err := blacklistModel.Get(l.ctx)
	if err != nil {
		l.Errorf("GetBlacklistConfig error: %T", err)
		return &types.BlacklistConfigResp{
			Code: -1,
			Msg:  "获取黑名单配置失败",
		}, nil
	}

	return &types.BlacklistConfigResp{
		Code: 0,
		Msg:  "success",
		Data: &types.BlacklistConfig{
			Revision:   doc.EditRevision(),
			Rules:      doc.Rules,
			Status:     doc.Status,
			UpdateTime: doc.UpdateTime.Format("2006-01-02 15:04:05"),
		},
	}, nil
}

// SaveBlacklistConfig 保存黑名单配置
func (l *BlacklistLogic) SaveBlacklistConfig(req *types.BlacklistConfigSaveReq) *response.Response {
	if req.Rules == nil || req.Status == nil || (*req.Status != "enable" && *req.Status != "disable") {
		return &response.Response{Code: xerr.ParamError, Msg: "黑名单参数错误"}
	}
	if _, issues := utils.ParseBlacklistRules(*req.Rules); len(issues) > 0 {
		return &response.Response{Code: xerr.ParamError, Msg: "黑名单规则有误", Data: map[string]any{"errors": issues}}
	}

	doc := &model.BlacklistConfig{Rules: *req.Rules, Status: *req.Status}
	blacklistModel := model.NewBlacklistConfigModel(l.svcCtx.MongoDB)
	var revision string
	if req.Revision != nil {
		revision = *req.Revision
		if revision == "" || strings.TrimSpace(revision) != revision {
			return &response.Response{Code: xerr.ParamError, Msg: "黑名单版本错误"}
		}
	}
	err := blacklistModel.SaveIfCurrent(l.ctx, doc, revision)
	if err == model.ErrBlacklistConflict {
		return &response.Response{Code: 409, Msg: "黑名单配置已变更，请重新读取"}
	}
	if err != nil {
		l.Errorf("SaveBlacklistConfig error: %T", err)
		return &response.Response{Code: -1, Msg: "保存黑名单配置失败"}
	}

	l.updateBlacklistCache(doc.Rules, doc.Status)
	return &response.Response{Code: 0, Msg: "保存成功", Data: map[string]string{"revision": doc.EditRevision()}}
}

// updateBlacklistCache 更新黑名单缓存到Redis
func (l *BlacklistLogic) updateBlacklistCache(rules, status string) {
	if l.svcCtx.RedisClient == nil {
		return
	}

	ctx := context.Background()
	key := "cscan:blacklist:rules"

	if status != "enable" {
		// 禁用时删除缓存
		l.svcCtx.RedisClient.Del(ctx, key)
		return
	}

	// 启用时更新缓存
	l.svcCtx.RedisClient.Set(ctx, key, rules, 0)
}

// GetBlacklistRules 获取黑名单规则列表（供Worker调用）
func (l *BlacklistLogic) GetBlacklistRules() (*types.BlacklistRulesResp, error) {
	blacklistModel := model.NewBlacklistConfigModel(l.svcCtx.MongoDB)
	rules, err := blacklistModel.GetRules(l.ctx)
	if err != nil {
		l.Errorf("GetBlacklistRules error: %T", err)
		return &types.BlacklistRulesResp{
			Code: -1,
			Msg:  "获取黑名单规则失败",
		}, nil
	}

	return &types.BlacklistRulesResp{
		Code:  0,
		Msg:   "success",
		Rules: rules,
	}, nil
}
