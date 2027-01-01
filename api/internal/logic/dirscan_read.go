package logic

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
)

// DirScanLogic 读取目录列表与详情。
type DirScanLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewDirScanLogic(ctx context.Context, svcCtx *svc.ServiceContext) *DirScanLogic {
	return &DirScanLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// getDirScanModel 获取目录扫描结果model（全局集合 dirscan_result）
func (l *DirScanLogic) getModel() *model.DirScanResultModel {
	return model.NewDirScanResultModel(l.svcCtx.MongoDB)
}

// GetDirScanDetail 按id取单条详情（含request/response大字段）
func (l *DirScanLogic) GetDirScanDetail(req *types.DirScanDetailReq) (*types.DirScanDetailResp, error) {
	id := strings.TrimSpace(req.Id)
	if id == "" {
		return &types.DirScanDetailResp{Code: 400, Msg: "id不能为空"}, nil
	}
	if _, err := primitive.ObjectIDFromHex(id); err != nil {
		return &types.DirScanDetailResp{Code: 400, Msg: "记录编号无效"}, nil
	}

	m := l.getModel()
	doc, err := m.FindByID(l.ctx, id)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		l.Errorf("directory record lookup failed (%T)", err)
		return &types.DirScanDetailResp{Code: 503, Msg: "记录暂时无法读取，请稍后重试"}, nil
	}
	if doc == nil {
		return &types.DirScanDetailResp{Code: 404, Msg: "未找到该目录扫描结果"}, nil
	}

	data := DirectoryItem(doc)
	data.Request = doc.Request
	data.Response = doc.Response
	return &types.DirScanDetailResp{Code: 0, Msg: "success", Data: data}, nil
}

// GetDirScanList 目录扫描列表。
func (l *DirScanLogic) GetDirScanList(req *types.DirScanResultListReq) (*types.DirScanResultListResp, error) {
	// 列表投影：排除request/response大字段
	projection := bson.M{
		"request":  0,
		"response": 0,
	}

	// 构造 $and 条件
	var andConditions []bson.M

	if req.TaskId != "" {
		andConditions = append(andConditions, bson.M{"main_task_id": req.TaskId})
	}
	if req.TargetId != "" {
		targetType, targetValue, err := model.DecodeTargetID(req.TargetId)
		if err != nil {
			return &types.DirScanResultListResp{Code: 400, Msg: "目标编号无效"}, nil
		}
		andConditions = append(andConditions, bson.M{"host": hostFilterForTarget(targetType, targetValue)})
	}
	if req.Authority != "" {
		andConditions = append(andConditions, bson.M{"authority": bson.M{"$regex": regexp.QuoteMeta(req.Authority), "$options": "i"}})
	}
	if req.Url != "" {
		andConditions = append(andConditions, bson.M{"url": bson.M{"$regex": regexp.QuoteMeta(req.Url), "$options": "i"}})
	}
	if req.Path != "" {
		andConditions = append(andConditions, bson.M{"path": bson.M{"$regex": regexp.QuoteMeta(req.Path), "$options": "i"}})
	}
	if req.StatusCode > 0 {
		andConditions = append(andConditions, bson.M{"status_code": req.StatusCode})
	}
	if req.SizeMin != nil || req.SizeMax != nil {
		sizeFilter := bson.M{}
		if req.SizeMin != nil {
			sizeFilter["$gte"] = *req.SizeMin
		}
		if req.SizeMax != nil {
			sizeFilter["$lte"] = *req.SizeMax
		}
		andConditions = append(andConditions, bson.M{"content_length": sizeFilter})
	}
	if req.Query != "" {
		q := regexp.QuoteMeta(req.Query)
		andConditions = append(andConditions, bson.M{"$or": []bson.M{
			{"url": bson.M{"$regex": q, "$options": "i"}},
			{"path": bson.M{"$regex": q, "$options": "i"}},
			{"title": bson.M{"$regex": q, "$options": "i"}},
		}})
	}

	filter := bson.M{}
	if len(andConditions) > 0 {
		filter["$and"] = andConditions
	}

	req.Page, req.PageSize = normalizeListPage(req.Page, req.PageSize)

	m := l.getModel()

	var total int64
	var err error
	if len(filter) == 0 {
		total, err = m.EstimatedCount(l.ctx)
	} else {
		total, err = m.CountByFilter(l.ctx, filter)
	}
	if err != nil {
		return nil, fmt.Errorf("统计失败: %w", err)
	}

	sortField := req.SortField
	sortOrder := req.SortOrder

	opts := options.Find().
		SetSkip(int64((req.Page - 1) * req.PageSize)).
		SetLimit(int64(req.PageSize)).
		SetProjection(projection)

	sortValue := -1
	if sortOrder == "asc" {
		sortValue = 1
	}
	// 相同时间或排序值的记录也保持稳定顺序，避免跨页导出重复或漏行。
	order := bson.D{{Key: "create_time", Value: -1}, {Key: "_id", Value: -1}}
	fields := map[string]string{
		"statusCode": "status_code", "contentLength": "content_length", "contentWords": "content_words",
		"contentLines": "content_lines", "duration": "duration",
	}
	if key, ok := fields[sortField]; ok {
		order = append(bson.D{{Key: key, Value: sortValue}}, order...)
	}
	opts.SetSort(order)

	cursor, err := m.Collection().Find(l.ctx, filter, opts)
	if err != nil {
		return nil, fmt.Errorf("查询失败: %w", err)
	}
	defer cursor.Close(l.ctx)

	var docs []model.DirScanResult
	if err = cursor.All(l.ctx, &docs); err != nil {
		return nil, fmt.Errorf("解码失败: %w", err)
	}
	if docs == nil {
		docs = []model.DirScanResult{}
	}

	respList := make([]*types.DirScanResult, 0, len(docs))
	for _, d := range docs {
		respList = append(respList, DirectoryItem(&d))
	}

	return &types.DirScanResultListResp{
		Code: 0, Msg: "success", Page: req.Page, PageSize: req.PageSize, Total: total, List: respList,
	}, nil
}

// DirectoryItem maps the business fields of an authorized directory record.
func DirectoryItem(d *model.DirScanResult) *types.DirScanResult {
	createTime := ""
	if !d.CreateTime.IsZero() {
		createTime = inventoryResultTime(d.CreateTime)
	}
	updateTime := ""
	if !d.UpdateTime.IsZero() {
		updateTime = inventoryResultTime(d.UpdateTime)
	}
	scanTime := ""
	if !d.ScanTime.IsZero() {
		scanTime = inventoryResultTime(d.ScanTime)
	}
	return &types.DirScanResult{
		Id:            d.Id.Hex(),
		MainTaskId:    d.MainTaskId,
		Authority:     d.Authority,
		Host:          d.Host,
		Port:          d.Port,
		URL:           d.URL,
		Path:          d.Path,
		StatusCode:    d.StatusCode,
		ContentLength: d.ContentLength,
		ContentType:   d.ContentType,
		Title:         d.Title,
		RedirectURL:   d.RedirectURL,
		ContentWords:  d.ContentWords,
		ContentLines:  d.ContentLines,
		Duration:      d.Duration,
		CreateTime:    createTime,
		UpdateTime:    updateTime,
		ScanTime:      scanTime,
	}
}
