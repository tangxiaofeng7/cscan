package worker

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// WorkerVulReverifyHandler Worker 复测完成后回传单条漏洞复验结果
// POST /api/v1/worker/task/vul/reverify  （worker 专用，需 Install Key 认证）
func WorkerVulReverifyHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.WorkerVulReverifyReq
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			httpx.OkJson(w, &types.WorkerVulReverifyResp{Code: 400, Msg: "参数解析失败"})
			return
		}
		if _, err := primitive.ObjectIDFromHex(req.VulnId); err != nil || req.Conclusion == "" {
			httpx.OkJson(w, &types.WorkerVulReverifyResp{Code: 400, Msg: "复验记录编号或结论无效"})
			return
		}

		// 校验结论取值
		switch req.Conclusion {
		case model.ReverifyConclusionFixed,
			model.ReverifyConclusionStillVuln,
			model.ReverifyConclusionInconclusive,
			model.ReverifyConclusionUnreachable,
			model.ReverifyConclusionReachableUntested:
		default:
			httpx.OkJson(w, &types.WorkerVulReverifyResp{Code: 400, Msg: "未知复验结论"})
			return
		}

		reverifyAt := time.Now()
		if req.ReverifyAt != "" {
			t, err := time.Parse(time.RFC3339, req.ReverifyAt)
			if err != nil || t.IsZero() {
				httpx.OkJson(w, &types.WorkerVulReverifyResp{Code: 400, Msg: "复验时间无效"})
				return
			}
			reverifyAt = t
		}

		result := &model.VulReverifyResult{
			TaskID:     req.TaskID,
			Conclusion: req.Conclusion,
			Evidence:   req.Evidence,
			Reviewer:   req.Reviewer,
			Message:    req.Message,
			ReverifyAt: reverifyAt,
		}

		vulModel := svcCtx.GetVulModel()
		if err := vulModel.ApplyReverifyResult(r.Context(), req.VulnId, result); err != nil {
			if errors.Is(err, model.ErrReverifyConflict) {
				httpx.OkJson(w, &types.WorkerVulReverifyResp{Code: 409, Msg: "记录已更新或已移除，未写入复验结果"})
				return
			}
			logx.Errorf("[WorkerVulReverify] ApplyReverifyResult failed: %T", err)
			httpx.OkJson(w, &types.WorkerVulReverifyResp{Code: 500, Msg: "写入复验结果失败"})
			return
		}

		logic.InvalidateVulStats(svcCtx)
		httpx.OkJson(w, &types.WorkerVulReverifyResp{Code: 0, Msg: "success", Success: true})
	}
}
