package logic

import (
	"context"
	"errors"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

type UserOnboardingLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUserOnboardingLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UserOnboardingLogic {
	return &UserOnboardingLogic{Logger: logx.WithContext(ctx), ctx: ctx, svcCtx: svcCtx}
}

// UserOnboardingStatus 返回当前用户首次引导是否已完成。
// 完成条件：用户已显式完成/跳过引导（OnboardingDone），或本人已创建过记录（老用户不重复弹窗）。
func (l *UserOnboardingLogic) UserOnboardingStatus() (*types.UserOnboardingStatusResp, error) {
	uid := middleware.GetUserId(l.ctx)
	if uid == "" {
		return &types.UserOnboardingStatusResp{Code: 401, Msg: "未认证"}, nil
	}
	done, err := l.svcCtx.UserModel.GetOnboardingDone(l.ctx, uid, middleware.GetSessionVersion(l.ctx))
	if errors.Is(err, mongo.ErrNoDocuments) {
		return &types.UserOnboardingStatusResp{Code: 401, Msg: "登录已失效，请重新登录"}, nil
	}
	if err != nil {
		logx.Errorf("[Onboarding] query user failed: %T", err)
		return &types.UserOnboardingStatusResp{Code: 500, Msg: "系统错误"}, nil
	}
	if !done {
		// 其他用户的记录不代表当前账号已经看过引导。
		n, cerr := l.svcCtx.GetMainTaskModel().Count(l.ctx, bson.M{"created_by": uid})
		if cerr == nil && n > 0 {
			done = true
		}
	}
	return &types.UserOnboardingStatusResp{Code: 0, Msg: "success", Done: done}, nil
}

// UserOnboardingComplete 标记当前用户首次引导已完成（完成或跳过均调用）
func (l *UserOnboardingLogic) UserOnboardingComplete() (*types.BaseResp, error) {
	uid := middleware.GetUserId(l.ctx)
	if uid == "" {
		return &types.BaseResp{Code: 401, Msg: "未认证"}, nil
	}
	version := middleware.GetSessionVersion(l.ctx)
	if err := l.svcCtx.UserModel.SetOnboardingDone(l.ctx, uid, version); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return userChanged(), nil
		}
		logx.Errorf("[Onboarding] set done failed: %T", err)
		return &types.BaseResp{Code: 500, Msg: "更新失败"}, nil
	}
	return &types.BaseResp{Code: 0, Msg: "success"}, nil
}
