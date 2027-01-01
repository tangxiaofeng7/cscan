package logic

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type AssetUpdateLabelsLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetUpdateLabelsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetUpdateLabelsLogic {
	return &AssetUpdateLabelsLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func sortedJoinLabels(labels []string) string {
	cp := slices.Clone(labels)
	slices.Sort(cp)
	for i, label := range cp {
		if label == "" || strings.ContainsAny(label, ",\"\n\r") {
			cp[i] = strconv.Quote(label)
		}
	}
	return strings.Join(cp, ", ")
}

// 单标签增删可在新快照上重试，整组替换遇到并发更改则提示用户重新核对。
func changeAssetLabels(ctx context.Context, s *svc.ServiceContext, id string, retry bool, modify func([]string) []string) (*types.BaseResp, error) {
	if _, err := primitive.ObjectIDFromHex(id); err != nil {
		return &types.BaseResp{Code: 400, Msg: "资产ID无效"}, nil
	}
	m := s.GetAssetModel()
	finish := func(doc *model.Asset) error {
		if err := s.GetAssetHistoryModel().EnsureManualHistory(ctx, doc); err != nil {
			logx.WithContext(ctx).Errorf("[AssetLabels] insert history failed: %T", err)
			return err
		}
		if err := m.CompleteManual(ctx, doc); err != nil {
			logx.WithContext(ctx).Errorf("[AssetLabels] confirm history failed: %T", err)
			return err
		}
		return nil
	}
	for attempt := 0; attempt < 12; attempt++ {
		current, err := m.FindById(ctx, id)
		if err != nil {
			logx.WithContext(ctx).Errorf("[AssetLabels] read failed: %T", err)
			return &types.BaseResp{Code: 500, Msg: "读取资产失败，未修改标签"}, nil
		}
		if current == nil {
			return &types.BaseResp{Code: 404, Msg: "资产不存在"}, nil
		}
		// A retry can already see the requested label state while its audit
		// event is still pending. Confirm that event before the no-op check.
		if current.PendingManual != nil {
			if err := finish(current); err != nil {
				// 目标资料可能已更新，但最后的回执清理仍可能失败。
				if current.PendingManual.ManualTarget != nil {
					invalidateAssetTargetCaches(s, "")
				}
				return &types.BaseResp{Code: 500, Msg: "原变更历史尚未确认，未修改标签，请核对记录"}, nil
			}
			invalidateAssetTargetCaches(s, "")
		}
		labels := modify(slices.Clone(current.Labels))
		oldValue, newValue := sortedJoinLabels(current.Labels), sortedJoinLabels(labels)
		if oldValue == newValue {
			return &types.BaseResp{Code: 0, Msg: "success"}, nil
		}
		history := model.SnapshotFromAsset(current, "", time.Now(), []model.FieldChange{
			{Field: "labels", OldValue: oldValue, NewValue: newValue},
		})
		history.Id = primitive.NewObjectID()
		ok, err := m.ReplaceLabelsIfCurrent(ctx, current, labels, history)
		if err != nil {
			invalidateAssetTargetCaches(s, "")
			logx.WithContext(ctx).Errorf("[AssetLabels] write failed: %T", err)
			return &types.BaseResp{Code: 500, Msg: "更新标签失败，请刷新后核对"}, nil
		}
		if !ok {
			if retry {
				continue
			}
			break
		}
		invalidateAssetTargetCaches(s, "")
		current.PendingManual = history
		if err := finish(current); err != nil {
			return &types.BaseResp{Code: 500, Msg: "标签已更新，变更历史尚未确认，请核对记录"}, nil
		}
		return &types.BaseResp{Code: 0, Msg: "success"}, nil
	}
	return &types.BaseResp{Code: 409, Msg: "标签已被其他请求修改，请刷新后重试"}, nil
}

// AssetUpdateLabels 更新资产标签。显式空数组表示清空，缺失或空白标签不覆盖已有记录。
func (l *AssetUpdateLabelsLogic) AssetUpdateLabels(req *types.AssetUpdateLabelsReq) (*types.BaseResp, error) {
	if req.Labels == nil {
		return &types.BaseResp{Code: 400, Msg: "请提供标签列表"}, nil
	}
	labels := make([]string, 0, len(req.Labels))
	seen := map[string]bool{}
	for _, raw := range req.Labels {
		label := strings.TrimSpace(raw)
		if label == "" {
			return &types.BaseResp{Code: 400, Msg: "标签不能为空"}, nil
		}
		if !seen[label] {
			labels = append(labels, label)
			seen[label] = true
		}
	}
	return changeAssetLabels(l.ctx, l.svcCtx, req.Id, false, func([]string) []string { return labels })
}

type AssetAddLabelLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetAddLabelLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetAddLabelLogic {
	return &AssetAddLabelLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// AssetAddLabel 添加资产标签
func (l *AssetAddLabelLogic) AssetAddLabel(req *types.AssetAddLabelReq) (*types.BaseResp, error) {
	label := strings.TrimSpace(req.Label)
	if label == "" {
		return &types.BaseResp{Code: 400, Msg: "标签不能为空"}, nil
	}
	return changeAssetLabels(l.ctx, l.svcCtx, req.Id, true, func(old []string) []string {
		if slices.Contains(old, label) {
			return old
		}
		return append(old, label)
	})
}

type AssetRemoveLabelLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetRemoveLabelLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetRemoveLabelLogic {
	return &AssetRemoveLabelLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// AssetRemoveLabel 删除资产标签，兼容旧数据中首尾带空格的标签。
func (l *AssetRemoveLabelLogic) AssetRemoveLabel(req *types.AssetRemoveLabelReq) (*types.BaseResp, error) {
	normalized := strings.TrimSpace(req.Label)
	if normalized == "" {
		return &types.BaseResp{Code: 400, Msg: "标签不能为空"}, nil
	}
	return changeAssetLabels(l.ctx, l.svcCtx, req.Id, true, func(old []string) []string {
		// Prefer an exact legacy label when it coexists with its trimmed form.
		target := req.Label
		if !slices.Contains(old, target) {
			target = normalized
		}
		return slices.DeleteFunc(old, func(label string) bool { return label == target })
	})
}
