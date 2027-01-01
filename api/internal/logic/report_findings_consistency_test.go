package logic

import (
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestReportFindingsConsistency(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name       string
		status     string
		conclusion string
		rows       []types.ReportVul
		stats      map[string]int
		valid      bool
	}{
		{"zero rows with findings", "SUCCESS", "FINDINGS", nil, nil, false},
		{"partial cannot be clear", "PARTIAL", "NO_FINDINGS", nil, nil, false},
		{"unknown contradicts clear", "SUCCESS", "NO_FINDINGS", nil, map[string]int{"unknown": 1}, false},
		{"negative count", "SUCCESS", "NOT_EVALUATED", nil, map[string]int{"high": -1}, false},
		{"unrecognized field", "SUCCESS", "NO_FINDINGS", nil, map[string]int{"unmapped": 0}, false},
		{"equal total different severity", "SUCCESS", "FINDINGS", []types.ReportVul{{Severity: "low"}}, map[string]int{"high": 1}, false},
		{"missing nonzero group", "SUCCESS", "FINDINGS", []types.ReportVul{{Severity: "low"}}, map[string]int{}, false},
		{"unknown conclusion", "SUCCESS", "unverified", nil, nil, false},
		{"positive rows contradict clear", "SUCCESS", "NO_FINDINGS", []types.ReportVul{{Severity: "low"}}, nil, false},
		{"partial with findings", "PARTIAL", "FINDINGS", []types.ReportVul{{Severity: "high"}}, map[string]int{"high": 1}, true},
		{"ungraded row", "SUCCESS", "FINDINGS", []types.ReportVul{{Severity: "other"}}, map[string]int{"unknown": 1}, true},
		{"partial assessment", "SUCCESS", "PARTIALLY_EVALUATED", nil, map[string]int{}, true},
		{"no applicable evidence", "PARTIAL", "NOT_EVALUATED", nil, nil, true},
		{"clear within scope", "SUCCESS", "NO_FINDINGS", nil, map[string]int{"unknown": 0}, true},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, s := setupReportMock(mt)
			meta, data := taskVersionFixture()
			meta.Status, data.Status = tc.status, tc.status
			meta.Source, data.Source = "execution", "execution"
			meta.VulCount, data.VulCount = len(tc.rows), len(tc.rows)
			data.Vuls, data.VulStats = tc.rows, tc.stats
			data.EvidenceState, data.EvidenceAt = "captured", data.GeneratedAt
			data.VulnerabilityConclusion = tc.conclusion
			queueReportUpload(mt)
			require.NoError(mt, reportStore(ctx, s).Insert(ctx, meta, &data))
			file, chunk := capturedReport(mt)
			queueReportRead(mt, file, chunk)
			resp, err := NewReportDetailLogic(ctx, s).ReportDetail(&types.ReportDetailReq{VersionId: meta.ID.Hex()})
			require.NoError(mt, err)
			queueReportRead(mt, file, chunk)
			raw, _, err := NewReportExportLogic(ctx, s).ReportExport(&types.ReportExportReq{VersionId: meta.ID.Hex()})
			if tc.valid {
				require.Zero(mt, resp.Code)
				require.NotNil(mt, resp.Data)
				require.NoError(mt, err)
				require.NotEmpty(mt, raw)
				if tc.conclusion == model.VulnerabilityConclusionFindings {
					checkReportCell(mt.T, raw, "概览", "B15", "有风险发现，详见留存记录")
				}
				return
			}
			require.Equal(mt, 409, resp.Code)
			require.Nil(mt, resp.Data)
			require.Error(mt, err)
			status, _ := ReportErrorStatus(err)
			require.Equal(mt, 409, status)
			require.Empty(mt, raw)
			raw, err = buildTaskXLSX(&data)
			require.Error(mt, err)
			require.Empty(mt, raw)
		})
	}
}
