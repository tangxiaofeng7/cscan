package report

import (
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
)

func ReportPeriodicGenerateHandler(s *svc.ServiceContext) http.HandlerFunc {
	return withReportAccess(s, func(w http.ResponseWriter, r *http.Request) {
		var req types.ReportPeriodicGenerateReq
		if !readReportForm(w, r, map[string]any{
			"versionId": &req.VersionId, "period": &req.Period, "end": &req.End,
		}) {
			httpResult(w, &types.BaseResp{Code: 400, Msg: "参数错误"})
			return
		}
		resp, err := logic.NewReportPeriodicGenerateLogic(r.Context(), s).PeriodicGenerate(&req)
		if err != nil {
			reportFailure(w, 500, "周期报告生成失败")
			return
		}
		httpResult(w, resp)
	})
}
