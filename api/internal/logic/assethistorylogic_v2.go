package logic

import (
	"context"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/xerr"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

type AssetHistoryV2Logic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetHistoryV2Logic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetHistoryV2Logic {
	return &AssetHistoryV2Logic{
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// AssetHistoryV2 retrieves historical scan versions for a specific asset
func (l *AssetHistoryV2Logic) AssetHistoryV2(req *types.AssetScanHistoryReq) (*types.AssetScanHistoryResp, error) {
	// Validate asset ID
	if req.AssetId == "" {
		return nil, xerr.NewParamError("asset_id is required")
	}
	if _, err := primitive.ObjectIDFromHex(req.AssetId); err != nil {
		return nil, xerr.NewParamError("资产编号无效")
	}
	startTime, endTime, message := parseDiffRange(req.StartTime, req.EndTime)
	if message != "" {
		return nil, xerr.NewParamError(message)
	}

	// Fetch asset
	assetModel := l.svcCtx.GetAssetModel()
	asset, err := assetModel.FindById(l.ctx, req.AssetId)
	if err != nil {
		return nil, xerr.NewServerError("查询资产失败")
	}
	if asset == nil {
		return nil, xerr.NewNotFoundError("资产不存在")
	}

	// The per-asset timeline only needs the paged field changes.
	versions := []types.HistoricalVersion{}
	if !req.FieldsOnly {
		historyService := svc.NewHistoryService(l.svcCtx.MongoClient.Database(l.svcCtx.Config.Mongo.DbName))
		historyResp, err := historyService.GetResultHistory(l.ctx, &svc.GetResultHistoryReq{
			Authority: asset.Authority, Host: asset.Host, Port: asset.Port, StartTime: startTime, EndTime: endTime,
		})
		if err != nil {
			return nil, err
		}
		for _, version := range historyResp.Versions {
			versions = append(versions, types.HistoricalVersion{
				VersionId: version.VersionId, ScanTimestamp: version.ScanTimestamp.Format(time.RFC3339),
				DirScanCount: version.DirScanCount, VulnScanCount: version.VulnScanCount, ChangesSummary: version.ChangesSummary,
			})
		}
	}

	// 同时查询字段级变更历史（原 V1 功能），供时间线组件使用
	historyModel := l.svcCtx.GetAssetHistoryModel()
	if req.PageSize == 0 {
		req.PageSize = 20
	}
	page, size := normalizeListPage(req.Page, req.PageSize)
	histories, total, err := historyModel.FieldChangesPage(l.ctx, asset.Id.Hex(), page, size)
	if err != nil {
		return nil, xerr.NewServerError("读取资产变更失败")
	}

	historyList := make([]types.AssetHistoryItem, 0, len(histories))
	for _, h := range histories {
		var changes []types.FieldChange
		for _, c := range h.Changes {
			changes = append(changes, types.FieldChange{
				Field:    c.Field,
				OldValue: c.OldValue,
				NewValue: c.NewValue,
			})
		}
		historyList = append(historyList, types.AssetHistoryItem{
			Id:         h.Id.Hex(),
			Authority:  h.Authority,
			Host:       h.Host,
			Port:       h.Port,
			Service:    h.Service,
			Title:      h.Title,
			App:        h.App,
			HttpStatus: h.HttpStatus,
			TaskId:     h.TaskId,
			CreateTime: h.CreateTime.Local().Format("2006-01-02 15:04:05"),
			Changes:    changes,
		})
	}

	return &types.AssetScanHistoryResp{
		Page: page, PageSize: size, Total: total,
		Code:     0,
		Msg:      "success",
		Versions: versions,
		List:     historyList,
	}, nil
}
