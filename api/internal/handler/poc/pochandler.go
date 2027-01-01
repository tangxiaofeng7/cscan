package poc

import (
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// TagMappingListHandler POC标签映射列表
func TagMappingListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewTagMappingListLogic(r.Context(), svcCtx)
		resp, err := l.TagMappingList()
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// TagMappingSaveHandler 保存POC标签映射
func TagMappingSaveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.TagMappingSaveReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewTagMappingSaveLogic(r.Context(), svcCtx)
		resp, err := l.TagMappingSave(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// TagMappingDeleteHandler 删除POC标签映射
func TagMappingDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.TagMappingDeleteReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewTagMappingDeleteLogic(r.Context(), svcCtx)
		resp, err := l.TagMappingDelete(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// CustomPocListHandler 自定义POC列表
func CustomPocListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CustomPocListReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewCustomPocListLogic(r.Context(), svcCtx)
		resp, err := l.CustomPocList(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// CustomPocCategoriesHandler 自定义POC筛选维度与数量统计
func CustomPocCategoriesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CustomPocCategoriesReq
		// 允许空请求体：所有筛选字段均可选（分面计数随筛选条件联动）
		if err := httpx.Parse(r, &req); err != nil {
			req = types.CustomPocCategoriesReq{}
		}

		l := logic.NewCustomPocCategoriesLogic(r.Context(), svcCtx)
		resp, err := l.CustomPocCategories(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// CustomPocSaveHandler 保存自定义POC
func CustomPocSaveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CustomPocSaveReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewCustomPocSaveLogic(r.Context(), svcCtx)
		resp, err := l.CustomPocSave(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// CustomPocDeleteHandler 删除自定义POC
func CustomPocDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CustomPocDeleteReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewCustomPocDeleteLogic(r.Context(), svcCtx)
		resp, err := l.CustomPocDelete(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// CustomPocBatchImportHandler 批量导入自定义POC
func CustomPocBatchImportHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CustomPocBatchImportReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewCustomPocBatchImportLogic(r.Context(), svcCtx)
		resp, err := l.CustomPocBatchImport(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// CustomPocClearAllHandler 清空自定义POC（支持按筛选条件）
func CustomPocClearAllHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CustomPocClearAllReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewCustomPocClearAllLogic(r.Context(), svcCtx)
		resp, err := l.CustomPocClearAll(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// CustomPocScanAssetsHandler 自定义POC扫描现有资产
func CustomPocScanAssetsHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.CustomPocScanAssetsReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewCustomPocScanAssetsLogic(r.Context(), svcCtx)
		resp, err := l.CustomPocScanAssets(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// NucleiTemplateListHandler Nuclei模板列表
func NucleiTemplateListHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.NucleiTemplateListReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewNucleiTemplateListLogic(r.Context(), svcCtx)
		resp, err := l.NucleiTemplateList(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// NucleiTemplateCategoriesHandler Nuclei模板筛选维度与数量统计
func NucleiTemplateCategoriesHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.NucleiTemplateCategoriesReq
		// 允许空请求体：所有筛选字段均可选（分面计数随筛选条件联动）
		if err := httpx.Parse(r, &req); err != nil {
			req = types.NucleiTemplateCategoriesReq{}
		}

		l := logic.NewNucleiTemplateCategoriesLogic(r.Context(), svcCtx)
		resp, err := l.NucleiTemplateCategories(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// NucleiTemplateSyncHandler 同步Nuclei模板（从前端上传）
func NucleiTemplateSyncHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.NucleiTemplateSyncReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		// 旧客户端可能在第一批请求清空整库。拒绝该请求，避免解析前丢失数据。
		if req.Force {
			httpx.OkJson(w, &types.NucleiTemplateSyncResp{
				Code: 400, Msg: "同步不支持清空模板库，请刷新页面后重新选择文件",
				ErrorCount: len(req.Templates),
			})
			return
		}

		// 如果有上传的模板，直接处理
		if req.Templates != nil {
			l := logic.NewNucleiTemplateSyncLogic(r.Context(), svcCtx)
			resp, err := l.SyncFromUpload(&req)
			if err != nil {
				response.Error(w, err)
				return
			}
			httpx.OkJson(w, resp)
			return
		}

		// 兼容旧的从服务器本地同步
		go svcCtx.SyncNucleiTemplates()
		httpx.OkJson(w, &types.BaseResp{Code: 0, Msg: "已收到同步请求，尚未确认是否有更新。"})
	}
}

// NucleiTemplateClearHandler 清空Nuclei模板
func NucleiTemplateClearHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := svcCtx.NucleiTemplateModel.DeleteAll(r.Context())
		if err != nil {
			httpx.OkJson(w, &types.BaseResp{Code: 500, Msg: "清空失败"})
			return
		}
		httpx.OkJson(w, &types.BaseResp{Code: 0, Msg: "清空成功"})
	}
}

// NucleiTemplateUpdateEnabledHandler 更新Nuclei模板启用状态
func NucleiTemplateUpdateEnabledHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.NucleiTemplateUpdateEnabledReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewNucleiTemplateUpdateEnabledLogic(r.Context(), svcCtx)
		resp, err := l.UpdateEnabled(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// NucleiTemplateDetailHandler Nuclei模板详情
func NucleiTemplateDetailHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.NucleiTemplateDetailReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewNucleiTemplateDetailLogic(r.Context(), svcCtx)
		resp, err := l.GetDetail(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// PocValidateHandler POC验证
func PocValidateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PocValidateReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewPocValidateLogic(r.Context(), svcCtx)
		resp, err := l.PocValidate(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		if resp != nil && resp.Code == 0 {
			resp.MCPBound = logic.BindMCPJob(r.Context(), svcCtx, logic.ValidationTask, resp.TaskId)
		}
		httpx.OkJson(w, resp)
	}
}

// PocBatchValidateHandler 批量POC验证
func PocBatchValidateHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PocBatchValidateReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewPocBatchValidateLogic(r.Context(), svcCtx)
		resp, err := l.PocBatchValidate(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		if resp != nil && resp.Code == 0 {
			resp.MCPBound = logic.BindMCPJob(r.Context(), svcCtx, logic.ValidationBatch, resp.BatchId)
		}
		httpx.OkJson(w, resp)
	}
}

// PocValidationResultQueryHandler 查询POC验证结果
func PocValidationResultQueryHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.PocValidationResultQueryReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewPocValidationResultQueryLogic(r.Context(), svcCtx)
		resp, err := l.PocValidationResultQuery(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}

// ValidatePocSyntaxHandler 验证POC语法
func ValidatePocSyntaxHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.ValidatePocSyntaxReq
		if err := httpx.Parse(r, &req); err != nil {
			response.ParamError(w, "请求参数格式错误")
			return
		}

		l := logic.NewValidatePocSyntaxLogic(r.Context(), svcCtx)
		resp, err := l.ValidatePocSyntax(&req)
		if err != nil {
			response.Error(w, err)
			return
		}
		httpx.OkJson(w, resp)
	}
}
