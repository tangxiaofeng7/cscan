package logic

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/mongo"
)

type AssetTargetUpdateLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetTargetUpdateLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetTargetUpdateLogic {
	return &AssetTargetUpdateLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// AssetTargetUpdate 更新顶层资产的用户字段（labels/memo/color_tag）。
// labels 为全量覆盖；memo/colorTag 指针语义：不传不更新，传空串即清空。
func (l *AssetTargetUpdateLogic) AssetTargetUpdate(req *types.AssetTargetUpdateReq) error {
	targetId := req.TargetId
	if _, _, err := model.DecodeTargetID(targetId); err != nil || strings.TrimSpace(targetId) != targetId {
		return xerr.NewParamError("目标编号无效")
	}

	if req.Registration != nil {
		if req.Labels != nil || req.Memo != nil || req.ColorTag != nil || req.Expected != nil {
			return xerr.NewParamError("请单独保存资产登记")
		}
		if req.RegistrationRevision == nil || *req.RegistrationRevision < 0 {
			return xerr.NewParamError("请刷新后核对登记版本")
		}
		if err := validateRegistration(req.Registration); err != nil {
			return xerr.NewParamError(err.Error())
		}
		actorID := middleware.GetUserId(l.ctx)
		if actorID == "" {
			return xerr.NewCodeErrorMsg(xerr.Unauthorized, "无法确认登记人，请重新登录")
		}
		defer invalidateAssetTargetCaches(l.svcCtx, targetId)
		err := l.svcCtx.GetAssetTargetMetaModel().SaveRegistration(l.ctx, targetId, *req.RegistrationRevision, model.RegistrationChange{
			ActorID: actorID, ActorName: middleware.GetUsername(l.ctx), After: *req.Registration, Reason: "更新资产登记",
		})
		if errors.Is(err, mongo.ErrNoDocuments) {
			return xerr.NewCodeErrorMsg(409, "登记已变化或目标已移除，请刷新核对后再保存")
		}
		return err
	}
	if req.RegistrationRevision != nil {
		return xerr.NewParamError("请单独保存资产登记")
	}
	next := model.InventoryDetails{Labels: req.Labels, Memo: req.Memo, ColorTag: req.ColorTag}
	if req.Expected == nil || !req.Expected.MatchesFields(next) {
		return xerr.NewParamError("请提交变更字段及对应原值，旧页面请刷新后重试")
	}
	// 回执中断时写入可能已提交，下一次核对需要重读。
	defer invalidateAssetTargetCaches(l.svcCtx, targetId)
	err := l.svcCtx.GetAssetTargetMetaModel().SaveInventoryDetails(l.ctx, targetId, *req.Expected, next)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return xerr.NewCodeErrorMsg(409, "资料已变化或目标已移除，请核对后再保存")
	}
	return err
}

func validateRegistration(r *types.InventoryRegistration) error {
	r.AssetAffiliation = strings.TrimSpace(r.AssetAffiliation)
	r.ResponsiblePerson = strings.TrimSpace(r.ResponsiblePerson)
	if utf8.RuneCountInString(r.AssetAffiliation) > 200 || utf8.RuneCountInString(r.ResponsiblePerson) > 200 {
		return fmt.Errorf("资产所属和负责人各不能超过 200 字")
	}
	return nil
}
