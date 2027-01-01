package logic

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ==================== 模板列表 ====================

type ScanTemplateListLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewScanTemplateListLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ScanTemplateListLogic {
	return &ScanTemplateListLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ScanTemplateListLogic) ScanTemplateList(req *types.ScanTemplateListReq, userId string) (*types.ScanTemplateListResp, error) {
	// L-2 修复：分页参数钳制（page>=1, 1<=pageSize<=100）
	req.Page, req.PageSize = model.NormalizePage(req.Page, req.PageSize)
	templates, total, err := l.svcCtx.ScanTemplateModel.SearchTemplates(
		l.ctx,
		req.Keyword,
		req.Category,
		req.Tags,
		req.Page,
		req.PageSize,
	)
	if err != nil {
		return &types.ScanTemplateListResp{Code: 500, Msg: "查询失败"}, nil
	}

	list := make([]types.ScanTemplate, 0, len(templates))
	for i := range templates {
		list = append(list, templateManagementItem(&templates[i]))
	}

	return &types.ScanTemplateListResp{
		Code:  0,
		Msg:   "success",
		Total: int(total),
		List:  list,
	}, nil
}

// ==================== 保存模板 ====================

type ScanTemplateSaveLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewScanTemplateSaveLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ScanTemplateSaveLogic {
	return &ScanTemplateSaveLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ScanTemplateSaveLogic) ScanTemplateSave(req *types.ScanTemplateSaveReq, userId string) (*types.BaseRespWithId, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return &types.BaseRespWithId{Code: xerr.ParamError, Msg: "模板名称不能为空"}, nil
	}

	template := &model.ScanTemplate{
		Name:        name,
		Description: req.Description,
		Category:    req.Category,
		Tags:        req.Tags,
		Config:      req.Config,
		SortNumber:  req.SortNumber,
	}
	if template.ManagementRestricted() {
		return &types.BaseRespWithId{Code: xerr.ParamError, Msg: "模板格式无效或包含受保护的内容"}, nil
	}
	if req.Id != "" {
		if id, err := primitive.ObjectIDFromHex(req.Id); err != nil || id.IsZero() {
			return &types.BaseRespWithId{Code: xerr.ParamError, Msg: "模板编号无效"}, nil
		}
	}

	// 检查名称是否重复
	exists, err := l.svcCtx.ScanTemplateModel.ExistsName(l.ctx, name, req.Id)
	if err != nil {
		return &types.BaseRespWithId{Code: 500, Msg: "检查名称失败"}, nil
	}
	if exists {
		return &types.BaseRespWithId{Code: 400, Msg: "模板名称已存在"}, nil
	}

	if req.Id != "" {
		// 更新
		existing, err := l.svcCtx.ScanTemplateModel.FindById(l.ctx, req.Id)
		if err != nil {
			return &types.BaseRespWithId{Code: 500, Msg: "查询模板失败"}, nil
		}
		if existing == nil {
			return &types.BaseRespWithId{Code: 400, Msg: "模板不存在"}, nil
		}

		// 内置模板不允许修改
		if existing.IsBuiltin {
			return &types.BaseRespWithId{Code: 403, Msg: "内置模板不允许修改"}, nil
		}

		err = l.svcCtx.ScanTemplateModel.Update(l.ctx, existing, template)
		if errors.Is(err, model.ErrTemplateImportConflict) {
			return &types.BaseRespWithId{Code: http.StatusConflict, Msg: "模板受保护或已变化，请刷新后重试"}, nil
		}
		if err != nil {
			return &types.BaseRespWithId{Code: 500, Msg: "更新失败"}, nil
		}
		return &types.BaseRespWithId{Code: 0, Msg: "更新成功", Id: req.Id}, nil
	}

	// 新增
	template.IsBuiltin = false
	err = l.svcCtx.ScanTemplateModel.Insert(l.ctx, template)
	if err != nil {
		return &types.BaseRespWithId{Code: 500, Msg: "创建失败"}, nil
	}

	return &types.BaseRespWithId{Code: 0, Msg: "创建成功", Id: template.Id.Hex()}, nil
}

// ==================== 删除模板 ====================

type ScanTemplateDeleteLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewScanTemplateDeleteLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ScanTemplateDeleteLogic {
	return &ScanTemplateDeleteLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ScanTemplateDeleteLogic) ScanTemplateDelete(req *types.ScanTemplateDeleteReq, userId string) (*types.BaseResp, error) {
	if id, err := primitive.ObjectIDFromHex(req.Id); err != nil || id.IsZero() {
		return &types.BaseResp{Code: xerr.ParamError, Msg: "模板编号无效"}, nil
	}
	template, err := l.svcCtx.ScanTemplateModel.FindById(l.ctx, req.Id)
	if err != nil {
		return &types.BaseResp{Code: 500, Msg: "查询模板失败"}, nil
	}
	if template == nil {
		return &types.BaseResp{Code: 400, Msg: "模板不存在"}, nil
	}

	// 内置模板不允许删除
	if template.IsBuiltin {
		return &types.BaseResp{Code: 403, Msg: "内置模板不允许删除"}, nil
	}

	deleted, err := l.svcCtx.ScanTemplateModel.DeleteCustom(l.ctx, template)
	if err != nil {
		return &types.BaseResp{Code: xerr.ServerError, Msg: "删除失败"}, nil
	}
	if !deleted {
		return &types.BaseResp{Code: http.StatusConflict, Msg: "模板已变化，请刷新后重试"}, nil
	}

	return &types.BaseResp{Code: 0, Msg: "删除成功"}, nil
}

// ==================== 模板详情 ====================

type ScanTemplateDetailLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewScanTemplateDetailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ScanTemplateDetailLogic {
	return &ScanTemplateDetailLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func templateManagementItem(t *model.ScanTemplate) types.ScanTemplate {
	if t.ManagementRestricted() {
		return types.ScanTemplate{Id: t.Id.Hex(), Name: "[redacted]", Restricted: true, IsBuiltin: t.IsBuiltin}
	}
	return types.ScanTemplate{
		Id: t.Id.Hex(), Name: t.Name, Description: t.Description, Category: t.Category,
		Tags: t.Tags, Config: t.Config, IsBuiltin: t.IsBuiltin, UseCount: t.UseCount,
		CreateTime: t.CreateTime.Local().Format("2006-01-02 15:04:05"),
	}
}

func (l *ScanTemplateDetailLogic) ScanTemplateDetail(req *types.ScanTemplateDetailReq) (*types.ScanTemplateDetailResp, error) {
	_, resp := readTemplateDetail(l.ctx, l.svcCtx.ScanTemplateModel, req.Id)
	return resp, nil
}

func readTemplateDetail(ctx context.Context, store *model.ScanTemplateModel, rawID string) (*model.ScanTemplate, *types.ScanTemplateDetailResp) {
	id, err := primitive.ObjectIDFromHex(rawID)
	if err != nil || id.IsZero() {
		return nil, &types.ScanTemplateDetailResp{Code: xerr.ParamError, Msg: "模板编号无效"}
	}
	template, err := store.FindById(ctx, rawID)
	if err != nil {
		return nil, &types.ScanTemplateDetailResp{Code: xerr.ServerError, Msg: "查询模板失败"}
	}
	if template == nil {
		return nil, &types.ScanTemplateDetailResp{Code: xerr.NotFound, Msg: "模板不存在"}
	}
	item := templateManagementItem(template)
	if item.Restricted {
		return nil, &types.ScanTemplateDetailResp{Code: xerr.Forbidden, Msg: "模板包含受保护的配置"}
	}
	return template, &types.ScanTemplateDetailResp{Code: xerr.OK, Msg: "success", Data: &item}
}

// ==================== 从任务创建模板 ====================

type ScanTemplateFromTaskLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewScanTemplateFromTaskLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ScanTemplateFromTaskLogic {
	return &ScanTemplateFromTaskLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ScanTemplateFromTaskLogic) ScanTemplateFromTask(req *types.ScanTemplateFromTaskReq, userId string) (*types.BaseRespWithId, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return &types.BaseRespWithId{Code: xerr.ParamError, Msg: "模板名称不能为空"}, nil
	}
	if model.PrivateSetting(name) || model.PrivateSetting(req.Description) {
		return &types.BaseRespWithId{Code: xerr.ParamError, Msg: "模板信息包含受保护的内容"}, nil
	}
	// 获取任务
	taskModel := l.svcCtx.GetMainTaskModel()
	task, err := taskModel.FindById(l.ctx, req.TaskId)
	if err != nil {
		return &types.BaseRespWithId{Code: 500, Msg: "查询任务失败"}, nil
	}
	if task == nil {
		return &types.BaseRespWithId{Code: 400, Msg: "任务不存在"}, nil
	}

	// 从任务配置中提取扫描配置（移除target等任务特定字段）
	if model.RestrictedConfig(task.Config) {
		return &types.BaseRespWithId{Code: xerr.ParamError, Msg: "任务配置无效或包含受保护的内容"}, nil
	}
	var taskConfig map[string]json.RawMessage
	if err := json.Unmarshal([]byte(task.Config), &taskConfig); err != nil || taskConfig == nil {
		return &types.BaseRespWithId{Code: 500, Msg: "解析任务配置失败"}, nil
	}

	// 移除任务特定字段，只保留扫描配置
	delete(taskConfig, "target")
	delete(taskConfig, "orgId")
	delete(taskConfig, "workers")
	delete(taskConfig, "subTaskIndex")
	delete(taskConfig, "subTaskTotal")

	configBytes, _ := json.Marshal(taskConfig)

	// 检查名称是否重复
	exists, err := l.svcCtx.ScanTemplateModel.ExistsName(l.ctx, name, "")
	if err != nil {
		return &types.BaseRespWithId{Code: 500, Msg: "检查名称失败"}, nil
	}
	if exists {
		return &types.BaseRespWithId{Code: 400, Msg: "模板名称已存在"}, nil
	}

	template := &model.ScanTemplate{
		Name:        name,
		Description: req.Description,
		Category:    "custom",
		Tags:        []string{"from-task"},
		Config:      string(configBytes),
		IsBuiltin:   false,
	}

	err = l.svcCtx.ScanTemplateModel.Insert(l.ctx, template)
	if err != nil {
		return &types.BaseRespWithId{Code: 500, Msg: "创建模板失败"}, nil
	}

	return &types.BaseRespWithId{Code: 0, Msg: "模板创建成功", Id: template.Id.Hex()}, nil
}

// ==================== 获取分类 ====================

type ScanTemplateCategoriesLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewScanTemplateCategoriesLogic(ctx context.Context, svcCtx *svc.ServiceContext) *ScanTemplateCategoriesLogic {
	return &ScanTemplateCategoriesLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *ScanTemplateCategoriesLogic) ScanTemplateCategories() (*types.ScanTemplateCategoriesResp, error) {
	categories, tags, err := l.svcCtx.ScanTemplateModel.PublicFacets(l.ctx)
	if err != nil {
		return &types.ScanTemplateCategoriesResp{Code: xerr.ServerError, Msg: "获取分类和标签失败"}, nil
	}
	if tags == nil {
		tags = []string{}
	}

	// 添加预定义分类
	predefinedCategories := []string{"quick", "standard", "full", "custom"}
	categoryMap := make(map[string]bool)
	for _, c := range categories {
		categoryMap[c] = true
	}
	for _, c := range predefinedCategories {
		if !categoryMap[c] {
			categories = append(categories, c)
		}
	}

	return &types.ScanTemplateCategoriesResp{
		Code:       0,
		Msg:        "success",
		Categories: categories,
		Tags:       tags,
	}, nil
}
