package dirscan

import (
	"errors"
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/mongo"
)

// ==================== 目录扫描结果 API ====================

// DirScanResultStatReq 统计请求
type DirScanResultStatReq struct{}

// DirScanResultStatResp 统计响应
type DirScanResultStatResp struct {
	Code int              `json:"code"`
	Msg  string           `json:"msg"`
	Stat map[string]int64 `json:"stat"`
}

// DirScanResultStatHandler 目录扫描结果统计
func DirScanResultStatHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		resultModel := model.NewDirScanResultModel(svcCtx.MongoDB)

		stat, err := resultModel.Stat(ctx)
		if err != nil {
			httpx.OkJson(w, &DirScanResultStatResp{Code: 500, Msg: "统计失败"})
			return
		}

		httpx.OkJson(w, &DirScanResultStatResp{
			Code: 0,
			Msg:  "success",
			Stat: stat,
		})
	}
}

// DirScanResultDeleteReq 删除请求
type DirScanResultDeleteReq = types.RecordDeleteReq

// DirScanResultDeleteResp 删除响应
type DirScanResultDeleteResp struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}

func deletionError(s *svc.ServiceContext, err error) (int, string) {
	switch {
	case errors.Is(err, model.ErrInvalidDirectoryIDs):
		return 400, "记录编号无效或重复"
	case errors.Is(err, mongo.ErrNoDocuments):
		return 404, "记录不存在"
	default:
		// 除明确拒绝授权外，写入错误可能发生在删除成功之后。
		var command mongo.CommandError
		if !errors.As(err, &command) || command.Code != 13 {
			logic.InvalidateInventoryQueries(s)
		}
		return 500, "删除失败，请刷新后核对"
	}
}

// DirScanResultDeleteHandler 删除目录扫描结果
func DirScanResultDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req DirScanResultDeleteReq
		if !middleware.ReadRecordChange(w, r, &req) {
			httpx.OkJson(w, &DirScanResultDeleteResp{Code: 400, Msg: "参数解析失败"})
			return
		}

		if req.Id == "" {
			httpx.OkJson(w, &DirScanResultDeleteResp{Code: 400, Msg: "ID不能为空"})
			return
		}

		ctx := r.Context()
		resultModel := model.NewDirScanResultModel(svcCtx.MongoDB)

		if err := resultModel.Delete(ctx, req.Id); err != nil {
			code, msg := deletionError(svcCtx, err)
			httpx.OkJson(w, &DirScanResultDeleteResp{Code: code, Msg: msg})
			return
		}

		logic.InvalidateInventoryQueries(svcCtx)
		httpx.OkJson(w, &DirScanResultDeleteResp{Code: 0, Msg: "删除成功"})
	}
}

// DirScanResultBatchDeleteReq 批量删除请求
type DirScanResultBatchDeleteReq = types.RecordBatchDeleteReq

// DirScanResultBatchDeleteResp 批量删除响应
type DirScanResultBatchDeleteResp struct {
	Code    int    `json:"code"`
	Msg     string `json:"msg"`
	Deleted int64  `json:"deleted"`
}

// DirScanResultBatchDeleteHandler 批量删除目录扫描结果
func DirScanResultBatchDeleteHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req DirScanResultBatchDeleteReq
		if !middleware.ReadRecordChange(w, r, &req) {
			httpx.OkJson(w, &DirScanResultBatchDeleteResp{Code: 400, Msg: "参数解析失败"})
			return
		}

		if len(req.Ids) == 0 {
			httpx.OkJson(w, &DirScanResultBatchDeleteResp{Code: 400, Msg: "ID列表不能为空"})
			return
		}

		ctx := r.Context()
		resultModel := model.NewDirScanResultModel(svcCtx.MongoDB)

		deleted, err := resultModel.DeleteByIds(ctx, req.Ids)
		if err == nil && deleted == 0 {
			err = mongo.ErrNoDocuments
		}
		if err != nil {
			code, msg := deletionError(svcCtx, err)
			httpx.OkJson(w, &DirScanResultBatchDeleteResp{Code: code, Msg: msg})
			return
		}

		logic.InvalidateInventoryQueries(svcCtx)
		msg := "删除成功"
		if deleted < int64(len(req.Ids)) {
			msg = "部分记录已不存在，请核对实际删除数量"
		}
		httpx.OkJson(w, &DirScanResultBatchDeleteResp{
			Code:    0,
			Msg:     msg,
			Deleted: deleted,
		})
	}
}

// DirScanResultClearReq 清空请求
type DirScanResultClearReq struct{}

// DirScanResultClearResp 清空响应
type DirScanResultClearResp struct {
	Code    int    `json:"code"`
	Msg     string `json:"msg"`
	Deleted int64  `json:"deleted"`
}

// DirScanResultClearHandler 清空目录扫描结果
func DirScanResultClearHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return logic.GlobalClearHandler(svcCtx, "dirscan_result")
}
