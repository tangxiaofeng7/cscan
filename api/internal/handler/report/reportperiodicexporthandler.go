package report

import (
	"net/http"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
)

func ReportPeriodicExportHandler(s *svc.ServiceContext) http.HandlerFunc {
	return withReportAccess(s, func(w http.ResponseWriter, r *http.Request) {
		var req types.ReportPeriodicExportReq
		if !readReportForm(w, r, map[string]any{
			"versionId": &req.VersionId, "period": &req.Period, "end": &req.End, "format": &req.Format,
		}) {
			reportFailure(w, 400, "参数错误")
			return
		}
		data, filename, err := logic.NewReportPeriodicExportLogic(r.Context(), s).PeriodicExport(&req)
		writeExport(w, data, filename, err)
	})
}
