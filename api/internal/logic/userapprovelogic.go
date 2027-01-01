package logic

import (
	"context"
	"errors"
	"fmt"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// UserApproveLogic 用户审核逻辑（仅允许 pending → enable）
type UserApproveLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUserApproveLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UserApproveLogic {
	return &UserApproveLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Approve 审核用户（通过或拒绝）
func (l *UserApproveLogic) Approve(req *types.UserApproveReq) (*types.BaseResp, error) {
	if req.Status != model.StatusEnable && req.Status != model.StatusDisable {
		return nil, xerr.NewParamError("审核状态无效")
	}
	oid, err := primitive.ObjectIDFromHex(req.Id)
	if err != nil || oid.IsZero() {
		return nil, xerr.NewParamError("无效的用户ID")
	}

	// 获取用户详情以检查状态
	user, err := l.svcCtx.UserModel.FindByObjectId(l.ctx, oid)
	if err != nil {
		logx.Errorf("[UserApprove] FindByObjectId failed: err=%T", err)
		return nil, xerr.NewServerError("读取用户失败，请稍后重试")
	}
	if user == nil {
		return nil, xerr.NewNotFoundError("用户不存在")
	}

	if refusal := accountChangeDenied(l.ctx, l.svcCtx, user, ""); refusal != nil {
		return refusal, nil
	}
	if req.Revision != "" && req.Revision != accountRevision(user) {
		return userChanged(), nil
	}
	if user.Status != "pending" {
		return nil, xerr.NewParamError("仅待审核用户可审核")
	}

	// 审核通过：enable；拒绝：disable
	newStatus := req.Status
	update := bson.M{"status": newStatus}
	if err := l.svcCtx.UserModel.UpdateAccount(l.ctx, user, update); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return userChanged(), nil
		}
		logx.Errorf("[UserApprove] Update user status failed: err=%T", err)
		return nil, xerr.NewServerError("审核失败，请稍后重试")
	}

	action := "已启用"
	if newStatus == model.StatusDisable {
		action = "已拒绝"
	}
	return &types.BaseResp{
		Code: 0,
		Msg:  fmt.Sprintf("用户 %s %s", user.Username, action),
	}, nil
}
