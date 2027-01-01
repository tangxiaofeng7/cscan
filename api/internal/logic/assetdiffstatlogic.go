package logic

import (
	"context"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
)

// AssetDiffStatLogic 资产变化快照聚合统计
type AssetDiffStatLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetDiffStatLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetDiffStatLogic {
	return &AssetDiffStatLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func parseDiffRange(from, to string) (start, end time.Time, message string) {
	var err error
	if from != "" {
		if start, err = time.Parse(time.RFC3339, from); err != nil {
			return start, end, "开始时间应为 RFC3339 格式"
		}
	}
	if to != "" {
		if end, err = time.Parse(time.RFC3339, to); err != nil {
			return start, end, "结束时间应为 RFC3339 格式"
		}
		if start.After(end) {
			return start, end, "开始时间不能晚于结束时间"
		}
	}
	return start, end, ""
}

// AssetDiffStat 按 diff_type + change_type 聚合计数
func (l *AssetDiffStatLogic) AssetDiffStat(req *types.AssetDiffStatReq) (*types.AssetDiffStatResp, error) {
	start, end, message := parseDiffRange(req.StartTime, req.EndTime)
	if message != "" {
		return &types.AssetDiffStatResp{Code: xerr.ParamError, Msg: message}, nil
	}
	diffModel := model.NewScanDiffModel(l.svcCtx.MongoDB)
	items, err := diffModel.Stat(l.ctx, start, end)
	if err != nil {
		l.Errorf("[AssetDiff] stat failed: %T", err)
		return &types.AssetDiffStatResp{Code: -1, Msg: "统计变化失败"}, nil
	}

	var total int64
	list := make([]types.AssetDiffStatItem, 0, len(items))
	for _, it := range items {
		total += it.Count
		list = append(list, types.AssetDiffStatItem{
			DiffType:   it.DiffType,
			ChangeType: it.ChangeType,
			Count:      it.Count,
		})
	}

	return &types.AssetDiffStatResp{
		Code:  0,
		Msg:   "success",
		Total: total,
		List:  list,
	}, nil
}
