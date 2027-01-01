package logic

import (
	"context"
	"encoding/json"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestReportContentCheckLifecycle(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("recorded after save, matched after read, never in the saved body", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		meta, data := taskVersionFixture()
		data.VersionId, data.ContentCheck = "", "legacy"
		queueReportUpload(mt)
		saveReport(ctx, s, &data.ReportVersionInfo, meta, &data)
		require.Equal(mt, "recorded", data.ContentCheck)
		id, err := primitive.ObjectIDFromHex(data.VersionId)
		require.NoError(mt, err)
		public, err := json.Marshal(data)
		require.NoError(mt, err)
		require.Contains(mt, string(public), `"contentCheck":"recorded"`)

		file, chunk := capturedReport(mt)
		queueReportRead(mt, file, chunk)
		var body map[string]any
		saved, err := reportStore(ctx, s).ReadWithMetadata(ctx, taskReportKind, "", id, &body)
		require.NoError(mt, err)
		require.NotEmpty(mt, saved.ContentSHA256)
		require.NotContains(mt, body, "contentCheck")
		require.Equal(mt, data.VersionId, body["versionId"])
		queueReportRead(mt, file, chunk)
		read, err := readTaskVersion(ctx, s, "", id)
		require.NoError(mt, err)
		require.Equal(mt, "matched", read.ContentCheck)
		require.Equal(mt, "recorded", data.ContentCheck)
	})

	for _, reason := range []string{"unavailable", "read-only", "write failed"} {
		mt.Run(reason, func(mt *mtest.T) {
			ctx, s := setupReportMock(mt)
			meta, data := taskVersionFixture()
			data.VersionId, data.ContentCheck = "", "matched"
			switch reason {
			case "unavailable":
				data.Unavailable = []string{"assets"}
			case "read-only":
				ctx = context.WithValue(ctx, middleware.TokenIdKey, "fixture")
			case "write failed":
				mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "fixture failure"}))
			}
			saveReport(ctx, s, &data.ReportVersionInfo, meta, &data)
			require.Empty(mt, data.VersionId)
			require.Empty(mt, data.ContentCheck)
			public, err := json.Marshal(data)
			require.NoError(mt, err)
			require.NotContains(mt, string(public), "contentCheck")
			if reason == "write failed" {
				require.Contains(mt, data.Unavailable, "snapshot")
			} else {
				require.Empty(mt, mt.GetAllStartedEvents())
			}
		})
	}
}

func TestReportContentCheckIgnoresStoredClaims(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, kind := range []string{taskReportKind, periodicReportKind} {
		for _, want := range []string{"matched", "legacy"} {
			mt.Run(kind+" "+want, func(mt *mtest.T) {
				ctx, s := setupReportMock(mt)
				meta, task := taskVersionFixture()
				task.ContentCheck = "legacy"
				if want == "legacy" {
					task.ContentCheck = "matched"
				}
				var payload any = &task
				if kind == periodicReportKind {
					meta.Kind, meta.TaskID, meta.TaskName, meta.Status = periodicReportKind, "", "", ""
					meta.Period, meta.Start, meta.End = "daily", "2026-12-23", "2026-12-23"
					payload = &types.ReportPeriodicData{
						ReportVersionInfo: task.ReportVersionInfo, Period: meta.Period, Start: meta.Start, End: meta.End,
						PrevStart: "2026-12-22", PrevEnd: "2026-12-22",
					}
				}
				queueReportUpload(mt)
				require.NoError(mt, reportStore(ctx, s).Insert(ctx, meta, payload))
				file, chunk := capturedReport(mt)
				if want == "legacy" {
					// Replay old metadata with no digest. An embedded claim must not
					// give an unverified version the appearance of a successful check.
					for i, field := range file {
						if field.Key == "metadata" {
							file[i].Value = meta
						}
					}
				}
				queueReportRead(mt, file, chunk)
				if kind == taskReportKind {
					data, err := readTaskVersion(ctx, s, "", meta.ID)
					require.NoError(mt, err)
					require.Equal(mt, want, data.ContentCheck)
					require.Equal(mt, "current", data.Source)
					require.Empty(mt, data.EvidenceState)
				} else {
					data, err := readPeriodicVersion(ctx, s, meta.ID.Hex(), "", "")
					require.NoError(mt, err)
					require.Equal(mt, want, data.ContentCheck)
					require.Equal(mt, "current", data.Source)
				}
			})
		}
	}
}

func TestReportContentCheckWorkbooks(t *testing.T) {
	for _, tc := range []struct{ check, text string }{
		{"recorded", "已记录保存时的正文摘要"},
		{"matched", "正文与保存时的摘要一致"},
		{"legacy", "旧版本缺少正文摘要，无法核对"},
		{"", ""},
	} {
		t.Run(tc.check, func(t *testing.T) {
			label := "个人版本正文核对"
			if tc.check == "" {
				label = ""
			}
			_, task := taskVersionFixture()
			task.ContentCheck = tc.check
			ref, err := buildTaskXLSX(&task)
			require.NoError(t, err)
			checkReportCell(t, ref, "概览", "B10", task.VersionId)
			checkReportCell(t, ref, "概览", "A17", label)
			checkReportCell(t, ref, "概览", "B17", tc.text)

			periodic := types.ReportPeriodicData{
				ReportVersionInfo: task.ReportVersionInfo, Period: "daily", Start: "2026-12-23", End: "2026-12-23",
				PrevStart: "2026-12-22", PrevEnd: "2026-12-22",
			}
			book, err := buildPeriodicXLSX(&periodic)
			require.NoError(t, err)
			checkReportCell(t, book, "概览", "B16", periodic.VersionId)
			checkReportCell(t, book, "概览", "A19", label)
			checkReportCell(t, book, "概览", "B19", tc.text)
			checkReportCell(t, book, "概览", "A20", "统计读取方式")
			checkReportCell(t, book, "概览", "B20", "未记录读取方式")

			task.Source, task.EvidenceState, task.EvidenceAt = "execution", "captured", "2026-12-24 16:00:00"
			task.VulnerabilityConclusion = model.VulnerabilityConclusionNoFindings
			snapshot, err := buildTaskXLSX(&task)
			require.NoError(t, err)
			checkReportCell(t, snapshot, "概览", "C15", "未逐条核对记录，无法排除等量替换")
			checkReportCell(t, snapshot, "概览", "B17", "快照中风险记录为零，无法据此证明当时没有风险")
			checkReportCell(t, snapshot, "概览", "A18", label)
			checkReportCell(t, snapshot, "概览", "B18", tc.text)
		})
	}
}
