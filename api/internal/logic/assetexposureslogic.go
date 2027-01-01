package logic

import (
	"context"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type AssetExposuresLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewAssetExposuresLogic(ctx context.Context, svcCtx *svc.ServiceContext) *AssetExposuresLogic {
	return &AssetExposuresLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func summaryAsset(ctx context.Context, s *svc.ServiceContext, id string) (*model.Asset, *xerr.CodeError) {
	if oid, err := primitive.ObjectIDFromHex(id); err != nil || oid.IsZero() {
		return nil, xerr.NewParamError("资产编号无效")
	}
	asset, err := s.GetAssetModel().FindById(ctx, id)
	if err != nil {
		logx.WithContext(ctx).Errorf("asset summary lookup failed: %T", err)
		return nil, xerr.NewServerError("查询失败")
	}
	if asset == nil {
		return nil, xerr.NewNotFoundError("资产不存在")
	}
	return asset, nil
}

func (l *AssetExposuresLogic) AssetExposures(req *types.AssetExposuresReq) (resp *types.AssetExposuresResp, err error) {
	asset, problem := summaryAsset(l.ctx, l.svcCtx, req.AssetId)
	if problem != nil {
		return &types.AssetExposuresResp{Code: problem.Code, Msg: problem.Msg}, nil
	}

	// Only fall back to host and port for legacy rows without an authority.
	filter := bson.M{
		"host": asset.Host, "port": asset.Port,
		"authority": bson.M{"$in": bson.A{asset.Authority, "", nil}},
	}
	projection := bson.M{"url": 1, "path": 1, "status_code": 1, "content_length": 1, "content_type": 1, "title": 1, "redirect_url": 1}
	dirScans, err := l.svcCtx.GetDirScanResultModel().FindByFilterWithSortAndProjection(l.ctx, filter, 1, 100, "", "", projection)
	if err != nil {
		l.Logger.Errorf("asset directory summary failed: %T", err)
		return &types.AssetExposuresResp{Code: 500, Msg: "查询失败"}, nil
	}

	vuls, err := l.svcCtx.GetVulModel().Find(l.ctx, filter, 1, 100)
	if err != nil {
		l.Logger.Errorf("asset findings summary failed: %T", err)
		return &types.AssetExposuresResp{Code: 500, Msg: "查询失败"}, nil
	}

	// 转换目录扫描结果
	dirScanResults := make([]types.DirScanResultItem, 0, len(dirScans))
	for _, ds := range dirScans {
		dirScanResults = append(dirScanResults, types.DirScanResultItem{
			URL:           ds.URL,
			Path:          ds.Path,
			Status:        ds.StatusCode,
			ContentLength: ds.ContentLength,
			ContentType:   ds.ContentType,
			Title:         ds.Title,
			RedirectURL:   ds.RedirectURL,
		})
	}

	// 转换漏洞扫描结果
	vulnResults := make([]types.VulnResultItem, 0, len(vuls))
	for _, v := range vuls {
		vulnResults = append(vulnResults, types.VulnResultItem{
			ID:           v.Id.Hex(),
			Name:         v.PocFile,
			Severity:     v.Severity,
			URL:          v.Url,
			CVE:          v.CveId,
			CVSS:         v.CvssScore,
			MatchedURL:   v.Url,
			DiscoveredAt: v.CreateTime.Format("2006-01-02 15:04:05"),
		})
	}

	return &types.AssetExposuresResp{
		Code:           0,
		Msg:            "success",
		DirScanResults: dirScanResults,
		VulnResults:    vulnResults,
	}, nil
}
