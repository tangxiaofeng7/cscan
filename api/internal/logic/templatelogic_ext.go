package logic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/jsonform"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ==================== 导出模板 ====================

type ScanTemplateExportLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewScanTemplateExportLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ScanTemplateExportLogic {
	return &ScanTemplateExportLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ScanTemplateExportLogic) ScanTemplateExport(req *types.ScanTemplateExportReq) (*types.ScanTemplateExportResp, error) {
	var templates []model.ScanTemplate
	var err error

	if len(req.Ids) > 0 {
		// 先校验整个选择，再一次读取并恢复请求顺序。任何缺失都不能变成部分成功。
		ids := make([]primitive.ObjectID, 0, len(req.Ids))
		positions := make(map[primitive.ObjectID]int, len(req.Ids))
		for i, raw := range req.Ids {
			id, err := primitive.ObjectIDFromHex(raw)
			if _, duplicate := positions[id]; err != nil || id.IsZero() || duplicate {
				return &types.ScanTemplateExportResp{Code: xerr.ParamError, Msg: "模板编号无效或重复"}, nil
			}
			positions[id] = i
			ids = append(ids, id)
		}
		rows, err := l.svcCtx.ScanTemplateModel.Find(l.ctx, bson.M{"_id": bson.M{"$in": ids}}, 0, 0)
		if err != nil {
			return &types.ScanTemplateExportResp{Code: xerr.ServerError, Msg: "查询模板失败"}, nil
		}
		if len(rows) != len(ids) {
			return &types.ScanTemplateExportResp{Code: xerr.NotFound, Msg: "部分模板不存在"}, nil
		}
		templates = make([]model.ScanTemplate, len(ids))
		for _, row := range rows {
			templates[positions[row.Id]] = row
		}
	} else {
		// 导出所有模板
		templates, err = l.svcCtx.ScanTemplateModel.FindAll(l.ctx)
		if err != nil {
			return &types.ScanTemplateExportResp{Code: 500, Msg: "查询模板失败"}, nil
		}
	}

	// 转换为导出格式
	exportData := make([]types.ScanTemplateExportItem, 0, len(templates))
	for _, t := range templates {
		if t.ManagementRestricted() {
			return &types.ScanTemplateExportResp{Code: xerr.Forbidden, Msg: "所选模板包含受保护的配置"}, nil
		}
		exportData = append(exportData, types.ScanTemplateExportItem{
			Name:        t.Name,
			Description: t.Description,
			Category:    t.Category,
			Tags:        t.Tags,
			Config:      t.Config,
		})
	}

	dataBytes, err := json.MarshalIndent(exportData, "", "  ")
	if err != nil {
		return &types.ScanTemplateExportResp{Code: 500, Msg: "序列化失败"}, nil
	}

	return &types.ScanTemplateExportResp{
		Code: 0,
		Msg:  "success",
		Data: string(dataBytes),
	}, nil
}

// ==================== 导入模板 ====================

type ScanTemplateImportLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewScanTemplateImportLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ScanTemplateImportLogic {
	return &ScanTemplateImportLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// 导入内容也是独立的 JSON。先核对整批结构，避免后出现的同名字段改变覆盖对象。
func readTemplateBatch(data string) ([]types.ScanTemplateExportItem, bool) {
	var rows []json.RawMessage
	if json.Unmarshal([]byte(data), &rows) != nil || len(rows) == 0 {
		return nil, false
	}
	items := make([]types.ScanTemplateExportItem, len(rows))
	for i, raw := range rows {
		fields, ok := jsonform.Object(json.NewDecoder(bytes.NewReader(raw)))
		if !ok || !jsonform.StringLists(fields, "tags") {
			return nil, false
		}
		for key, value := range fields {
			switch key {
			case "name", "description", "category", "config":
				if value == nil {
					return nil, false
				}
			case "tags":
			default:
				return nil, false
			}
		}
		if json.Unmarshal(raw, &items[i]) != nil {
			return nil, false
		}
	}
	return items, true
}

func (l *ScanTemplateImportLogic) ScanTemplateImport(req *types.ScanTemplateImportReq, userId string) (*types.ScanTemplateImportResp, error) {
	importData, ok := readTemplateBatch(req.Data)
	if !ok {
		return &types.ScanTemplateImportResp{Code: 400, Msg: "数据格式无效"}, nil
	}

	resp := &types.ScanTemplateImportResp{Msg: "导入完成", Errors: []string{}}
	storageFailure := false
	for i, item := range importData {
		template := &model.ScanTemplate{
			Name:        item.Name,
			Description: item.Description,
			Category:    item.Category,
			Tags:        item.Tags,
			Config:      item.Config,
			IsBuiltin:   false,
		}
		if strings.TrimSpace(item.Name) == "" || template.ManagementRestricted() {
			resp.Errors = append(resp.Errors, fmt.Sprintf("第 %d 项名称或配置无效，或包含受保护的内容", i+1))
			continue
		}

		written, err := l.svcCtx.ScanTemplateModel.ImportCustom(l.ctx, template, req.SkipExisting)
		switch {
		case errors.Is(err, model.ErrTemplateImportConflict):
			resp.Errors = append(resp.Errors, fmt.Sprintf("第 %d 项为内置、重名或已变更的模板", i+1))
		case err != nil:
			storageFailure = true
			resp.Errors = append(resp.Errors, fmt.Sprintf("第 %d 项读取或写入失败", i+1))
		case written:
			resp.Imported++
		default:
			resp.Skipped++
		}
	}
	switch {
	case len(resp.Errors) == 0:
	case resp.Imported > 0:
		resp.Code, resp.Msg = 206, "部分导入"
	case storageFailure:
		resp.Code, resp.Msg = 500, "导入失败"
	default:
		resp.Code, resp.Msg = 400, "导入失败"
	}
	return resp, nil
}

// ==================== 使用模板 ====================

type ScanTemplateUseLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewScanTemplateUseLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ScanTemplateUseLogic {
	return &ScanTemplateUseLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ScanTemplateUseLogic) ScanTemplateUse(req *types.ScanTemplateUseReq) (*types.ScanTemplateDetailResp, error) {
	current, resp := readTemplateDetail(l.ctx, l.svcCtx.ScanTemplateModel, req.Id)
	if current == nil {
		return resp, nil
	}
	updated, err := l.svcCtx.ScanTemplateModel.RecordVisibleUse(l.ctx, current)
	if err != nil {
		return &types.ScanTemplateDetailResp{Code: xerr.ServerError, Msg: "记录模板使用次数失败"}, nil
	}
	if !updated {
		return &types.ScanTemplateDetailResp{Code: http.StatusConflict, Msg: "模板已变化，请刷新后重试"}, nil
	}
	resp.Data.UseCount++
	return resp, nil
}
