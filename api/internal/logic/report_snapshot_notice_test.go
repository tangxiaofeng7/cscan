package logic

import (
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
)

func TestSnapshotWorkbookShowsSourceLimitsBesideOriginalConclusion(t *testing.T) {
	report := &types.ReportData{
		ReportVersionInfo: types.ReportVersionInfo{VersionId: "fixture", Source: "execution"},
		Status:            model.TaskStatusSuccess,
		EvidenceAt:        "2026-12-24 16:30:00", EvidenceState: "captured",
		VulnerabilityConclusion: model.VulnerabilityConclusionNoFindings,
	}
	raw, err := buildTaskXLSX(report)
	require.NoError(t, err)
	checkReportCell(t, raw, "概览", "B10", "fixture")
	checkReportCell(t, raw, "概览", "B12", "结束快照，按时间范围及资产、风险数量核对")
	checkReportCell(t, raw, "概览", "A15", "原任务评估结论")
	checkReportCell(t, raw, "概览", "B15", "在已评估范围内未发现风险")
	checkReportCell(t, raw, "概览", "C15", "未逐条核对记录，无法排除等量替换")
	checkReportCell(t, raw, "概览", "B16", report.EvidenceAt)
	checkReportCell(t, raw, "概览", "B17", "快照中风险记录为零，无法据此证明当时没有风险")

	report.Source, report.EvidenceState, report.EvidenceAt = "current", "unverified", ""
	raw, err = buildTaskXLSX(report)
	require.NoError(t, err)
	checkReportCell(t, raw, "概览", "A1", "台账参考版")
	checkReportCell(t, raw, "概览", "C15", "")
	checkReportCell(t, raw, "概览", "B15", "缺少可核实的评估证据，记录数为零不能证明未发现风险")
}
