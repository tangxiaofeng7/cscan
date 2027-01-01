package logic

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestReportPeriodRange(t *testing.T) {
	// Already Jan 1 in Shanghai.
	now := time.Date(2026, 12, 31, 16, 15, 0, 0, time.UTC)
	for _, tc := range []struct{ period, day, prev, start, end string }{
		{"daily", "", "2026-12-30", "2026-12-31", "2027-01-01"},
		{"daily", "2024-02-29", "2024-02-28", "2024-02-29", "2024-03-01"},
		{"weekly", "2027-01-01", "2026-12-19", "2026-12-26", "2027-01-02"},
		{"monthly", "2024-02-29", "2024-01-01", "2024-02-01", "2024-03-01"},
		{"monthly", "2026-03-31", "2026-02-01", "2026-03-01", "2026-04-01"},
		{"monthly", "2026-01-02", "2025-12-01", "2026-01-01", "2026-02-01"},
		{"monthly", "", "2026-11-01", "2026-12-01", "2027-01-01"},
	} {
		t.Run(tc.period+tc.day, func(t *testing.T) {
			got, err := reportPeriodRange(tc.period, tc.day, now)
			require.NoError(t, err)
			for _, point := range []struct {
				actual time.Time
				date   string
			}{{got.prevStart, tc.prev}, {got.start, tc.start}, {got.end, tc.end}} {
				require.Equal(t, point.date+"T00:00:00+08:00", point.actual.Format(time.RFC3339))
			}
		})
	}
	_, err := reportPeriodRange("daily", "2026-02-29", now)
	require.Error(t, err)
	_, err = reportPeriodRange("quarterly", "", now)
	require.Error(t, err)
	for _, period := range []string{"daily", "weekly", "monthly"} {
		_, err = reportPeriodRange(period, "2027-01-02", now)
		require.Error(t, err)
	}
	mt, err := reportPeriodRange("monthly", "2027-01-01", now)
	require.NoError(t, err)
	require.Equal(t, "2027-01-02", mt.end.Format(time.DateOnly))
	require.Equal(t, "2026-12-02", mt.prevEnd.Format(time.DateOnly))
	march := time.Date(2026, 3, 30, 12, 0, 0, 0, reportLocation)
	mt, err = reportPeriodRange("monthly", "2026-03-04", march)
	require.NoError(t, err)
	require.Equal(t, "2026-03-31", mt.end.Format(time.DateOnly))
	require.Equal(t, "2026-03-01", mt.prevEnd.Format(time.DateOnly))
}

func TestReportCertificateCutoffs(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, reportLocation)
	got := certAlertItems([]*model.Cert{
		{Authority: "expired", NotAfter: now.Add(-time.Hour)},
		{Authority: "soon", NotAfter: now.Add(168 * time.Hour)},
		{Authority: "later", NotAfter: now.Add(168*time.Hour + time.Second)},
		{Authority: "future-observation", NotAfter: now, UpdateTime: now.Add(time.Minute)},
		{},
	}, now)
	require.Len(t, got, 2)
	require.Equal(t, "expired", got[0].Status)
	require.Equal(t, "expiring", got[1].Status)
	require.Equal(t, "证书已过期", got[0].Summary)
	require.Equal(t, "2026-12-22 09:00:00", got[0].ExpiresAt)
	require.Equal(t, "证书即将过期", got[1].Summary)
}

func TestReportPeriodicVersions(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	count := func(n int) bson.D { return reportCursor("asset", bson.D{{Key: "n", Value: n}}) }
	group := func(key any, n int) bson.D { return bson.D{{Key: "_id", Value: key}, {Key: "count", Value: n}} }
	top := bson.D{{Key: "authority", Value: "record-A"}, {Key: "severity", Value: "high"}, {Key: "status", Value: "fixed"}, {Key: "create_time", Value: time.Date(2024, 2, 15, 11, 0, 0, 0, reportLocation)}}
	summary := reportCursor("vul", bson.D{
		{Key: "groups", Value: bson.A{group(" HIGH ", 1), group(nil, 2), group("", 3), group("unknown", 4), group("other", 5)}},
		{Key: "top", Value: bson.A{top}},
	})
	req := &types.ReportPeriodicGenerateReq{Period: "monthly", End: "2024-02-10"}
	standalone := mtest.CreateSuccessResponse(bson.E{Key: "isWritablePrimary", Value: true}, bson.E{Key: "maxWireVersion", Value: 17})
	stable := func(mt *mtest.T) {
		mt.AddMockResponses(standalone)
		for range 2 {
			mt.AddMockResponses(count(12), count(2), summary, count(0), count(0), reportCursor("vul"))
		}
	}
	mt.Run("true prior zero, inclusive dates and frozen export", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		stable(mt)
		queueReportUpload(mt)
		reader := NewReportPeriodicGenerateLogic(ctx, s)
		resp, err := reader.PeriodicGenerate(req)
		require.NoError(mt, err)
		require.Zero(mt, resp.Code)
		data := resp.Data
		require.NotEmpty(mt, data.VersionId)
		require.Equal(mt, "2024-02-01", data.Start)
		require.Equal(mt, "2024-02-29", data.End)
		require.Equal(mt, "2024-01-31", data.PrevEnd)
		require.EqualValues(mt, 12, data.Trend.NewAssetsDelta)
		require.EqualValues(mt, 15, data.NewVulns)
		require.EqualValues(mt, 14, data.NewVulnsBySeverity.Unknown)
		require.Len(mt, data.TopItems, 1)
		require.Equal(mt, "first_recorded", data.AssetBasis)
		require.Equal(mt, "fixed", data.TopItems[0].Status)
		require.Equal(mt, "rechecked", data.ReadConsistency)
		require.Equal(mt, "hello", mt.GetAllStartedEvents()[0].CommandName)
		for i, event := range mt.GetAllStartedEvents()[1:7] {
			// BSON maps may serialize equivalent operators in a different order.
			second := mt.GetAllStartedEvents()[7+i].Command
			require.JSONEq(mt, event.Command.Lookup("pipeline").String(), second.Lookup("pipeline").String())
			if i == 2 {
				order := []string{"pipeline", "2", "$facet", "top", "1", "$sort"}
				require.Equal(mt, event.Command.Lookup(order...), second.Lookup(order...))
				facet := event.Command.Lookup("pipeline", "2", "$facet").Document()
				require.Equal(mt, "$severity", facet.Lookup("groups", "0", "$group", "_id").StringValue())
				require.EqualValues(mt, 10, facet.Lookup("top", "2", "$limit").AsInt64())
			}
			require.Equal(mt, "aggregate", event.CommandName)
			require.NotEqual(mt, "cert", event.Command.Lookup("aggregate").StringValue())
			stage, field := "0", "create_time"
			if i == 1 || i == 4 {
				stage, field = "2", "resolution_events.at"
				require.Equal(mt, "fixed", event.Command.Lookup("pipeline", stage, "$match", "resolution_events.status").StringValue())
			}
			match := event.Command.Lookup("pipeline", stage, "$match").Document()
			rawRange := match.Lookup(field)
			if i == 0 || i == 3 {
				require.Equal(mt, "asset", event.Command.Lookup("aggregate").StringValue())
				rawRange = match.Lookup("$or", "0", "first_seen_time")
				require.Equal(mt, bson.TypeNull, match.Lookup("$or", "1", "first_seen_time").Type)
				for _, bound := range []string{"$gte", "$lt"} {
					require.Equal(mt, rawRange.Document().Lookup(bound).Time(), match.Lookup("$or", "1", "create_time", bound).Time())
				}
			}
			rng := rawRange.Document()
			require.Zero(mt, rng.Lookup("$lte").Type)
			start := rng.Lookup("$gte").Time().In(reportLocation)
			end := rng.Lookup("$lt").Time().In(reportLocation)
			if i >= 3 && i <= 5 {
				require.Equal(mt, "2024-01-01", start.Format(time.DateOnly))
				require.Equal(mt, "2024-02-01", end.Format(time.DateOnly))
			} else {
				require.Equal(mt, "2024-02-01", start.Format(time.DateOnly))
				require.Equal(mt, "2024-03-01", end.Format(time.DateOnly))
			}
		}
		file, chunk := capturedReport(mt)
		queueReportRead(mt, file, chunk)
		history, _ := reader.PeriodicGenerate(&types.ReportPeriodicGenerateReq{VersionId: data.VersionId})
		require.Equal(mt, "recorded", data.ContentCheck)
		wantHistory := *data
		wantHistory.ContentCheck = "matched"
		require.Equal(mt, &wantHistory, history.Data)
		queueReportRead(mt, file, chunk)
		exporter := NewReportPeriodicExportLogic(ctx, s)
		buf, filename, err := exporter.PeriodicExport(&types.ReportPeriodicExportReq{VersionId: data.VersionId})
		require.NoError(mt, err)
		require.Contains(mt, filename, "2024-02-01_2024-02-29")
		checkReportCell(mt.T, buf, "概览", "B2", "2024-02-01 ~ 2024-02-29")
		checkReportCell(mt.T, buf, "概览", "B11", "14")
		checkReportCell(mt.T, buf, "概览", "A4", "首次入库资产数")
		checkReportCell(mt.T, buf, "本期新增严重及高危前 10", "B2", "record-A")
		checkReportCell(mt.T, buf, "本期新增严重及高危前 10", "F2", "已修复")
		queueReportRead(mt, file, chunk)
		_, _, err = exporter.PeriodicExport(&types.ReportPeriodicExportReq{VersionId: data.VersionId, Period: "daily"})
		require.Error(mt, err)
		require.Contains(mt, err.Error(), "周期条件不一致")
	})
	mt.Run("missing previous data", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		failed := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "aggregation failed"})
		mt.AddMockResponses(standalone, count(12), count(2), summary, failed, count(0), reportCursor("vul"))
		resp, _ := NewReportPeriodicGenerateLogic(ctx, s).PeriodicGenerate(req)
		require.Zero(mt, resp.Code)
		require.EqualValues(mt, 12, resp.Data.NewAssets)
		require.ElementsMatch(mt, []string{"trend"}, resp.Data.Unavailable)
		require.Empty(mt, resp.Data.VersionId)
		_, err := buildPeriodicXLSX(resp.Data)
		require.Error(mt, err)
		require.Len(mt, mt.GetAllStartedEvents(), 7)
	})
	mt.Run("unavailable counts also suppress highlights", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		failed := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "aggregation failed"})
		mt.AddMockResponses(standalone, count(12), count(2), failed)
		resp, err := NewReportPeriodicGenerateLogic(ctx, s).PeriodicGenerate(req)
		require.NoError(mt, err)
		require.ElementsMatch(mt, []string{"trend", "newVulns", "topItems"}, resp.Data.Unavailable)
		require.Empty(mt, resp.Data.VersionId)
		require.Empty(mt, resp.Data.TopItems)
		require.Len(mt, mt.GetAllStartedEvents(), 4)
	})
	mt.Run("failed verification never falls back to a cached preview", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		failed := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "read failed"})
		mt.AddMockResponses(standalone, count(12), count(2), summary, count(0), count(0), reportCursor("vul"),
			count(12), count(2), summary, count(0), failed, reportCursor("vul"))
		resp, _ := NewReportPeriodicGenerateLogic(ctx, s).PeriodicGenerate(req)
		require.Zero(mt, resp.Code)
		require.Empty(mt, resp.Data.VersionId)
		require.Empty(mt, resp.Data.ReadConsistency)
		require.Equal(mt, []string{"trend"}, resp.Data.Unavailable)
		require.Len(mt, mt.GetAllStartedEvents(), 13)
	})
	mt.Run("drift confined to the comparison period", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		mt.AddMockResponses(standalone, count(12), count(2), summary, count(0), count(0), reportCursor("vul"),
			count(12), count(2), summary, count(0), count(1), reportCursor("vul"))
		resp, _ := NewReportPeriodicGenerateLogic(ctx, s).PeriodicGenerate(req)
		require.Equal(mt, 409, resp.Code)
		require.Equal(mt, "period_changed", resp.Reason)
		require.Nil(mt, resp.Data)
		require.Len(mt, mt.GetAllStartedEvents(), 13)
	})
	mt.Run("same totals with different highlights", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		changed := reportCursor("vul", bson.D{
			{Key: "groups", Value: bson.A{group("high", 1), group("unknown", 14)}},
			{Key: "top", Value: bson.A{append(top, bson.E{Key: "vul_name", Value: "test change"})}},
		})
		mt.AddMockResponses(standalone, count(12), count(2), summary, count(0), count(0), reportCursor("vul"),
			count(12), count(2), changed, count(0), count(0), reportCursor("vul"))
		resp, _ := NewReportPeriodicGenerateLogic(ctx, s).PeriodicGenerate(req)
		require.Equal(mt, 409, resp.Code)
		require.Equal(mt, "period_changed", resp.Reason)
		require.Nil(mt, resp.Data)
	})
	mt.Run("snapshot failure leaves an explicit preview only", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		failed := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "storage unavailable"})
		stable(mt)
		mt.AddMockResponses(failed)
		resp, _ := NewReportPeriodicGenerateLogic(ctx, s).PeriodicGenerate(req)
		require.Zero(mt, resp.Code)
		require.EqualValues(mt, 12, resp.Data.NewAssets)
		require.Equal(mt, []string{"snapshot"}, resp.Data.Unavailable)
		require.Empty(mt, resp.Data.VersionId)
	})
}

func TestReportWorkbookRejectsTruncation(t *testing.T) {
	data := &types.ReportData{Status: "SUCCESS", ReportVersionInfo: types.ReportVersionInfo{VersionId: primitive.NewObjectID().Hex(), Source: "current"}, Target: strings.Repeat("长", excelize.TotalCellChars+1)}
	_, err := buildTaskXLSX(data)
	require.Error(t, err)
	code, _ := ReportErrorStatus(err)
	require.Equal(t, 422, code)
}

func reportCursor(collection string, rows ...bson.D) bson.D {
	return mtest.CreateCursorResponse(0, "test."+collection, mtest.FirstBatch, rows...)
}

func setupReportMock(mt *mtest.T) (context.Context, *svc.ServiceContext) {
	s := &svc.ServiceContext{MongoDB: mt.DB}
	for range 5 {
		mt.AddMockResponses(mtest.CreateSuccessResponse())
	}
	s.GetMainTaskModel()
	s.GetAssetModel()
	s.GetVulModel()
	s.GetDirScanResultModel()
	mt.ClearMockResponses()
	mt.ClearEvents()
	return context.WithValue(mt.Context(), middleware.UserIdKey, "owner"), s
}

func queueReportUpload(mt *mtest.T) {
	mt.AddMockResponses(
		reportCursor("report_versions.files", bson.D{{Key: "_id", Value: primitive.NewObjectID()}}),
		mtest.CreateSuccessResponse(), mtest.CreateSuccessResponse(), mtest.CreateSuccessResponse(),
	)
}

// Capture the actual driver's GridFS inserts and replay the immutable bytes,
// without querying live tasks, assets or counters again.
func capturedReport(mt *mtest.T) (bson.D, bson.D) {
	var file, chunk bson.D
	for _, event := range mt.GetAllStartedEvents() {
		if event.CommandName != "insert" {
			continue
		}
		doc := event.Command.Lookup("documents", "0").Document()
		switch event.Command.Lookup("insert").StringValue() {
		case "report_versions.files":
			require.NoError(mt, bson.Unmarshal(doc, &file))
			require.Equal(mt, "owner", doc.Lookup("metadata", "owner").StringValue())
		case "report_versions.chunks":
			require.NoError(mt, bson.Unmarshal(doc, &chunk))
		}
	}
	require.NotEmpty(mt, file)
	require.NotEmpty(mt, chunk)
	mt.ClearMockResponses()
	mt.ClearEvents()
	return file, chunk
}

func queueReportRead(mt *mtest.T, file, chunk bson.D) {
	mt.AddMockResponses(reportCursor("report_versions.files", file),
		reportCursor("report_versions.files", file), reportCursor("report_versions.chunks", chunk))
}

func checkReportCell(t *testing.T, buf []byte, sheet, cell, want string) {
	t.Helper()
	wb, err := excelize.OpenReader(bytes.NewReader(buf))
	require.NoError(t, err)
	defer wb.Close()
	got, err := wb.GetCellValue(sheet, cell)
	require.NoError(t, err)
	require.Equal(t, want, got)
}

func TestReportTaskVersions(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("read, export and history use only the saved user version", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		id := primitive.NewObjectID()
		task := reportCursor("maintask", bson.D{{Key: "_id", Value: id}, {Key: "name", Value: "甲"}, {Key: "status", Value: "PARTIAL"}})
		assets := reportCursor("asset", bson.D{{Key: "authority", Value: "record-A"}, {Key: "screenshot", Value: "image-A"}})
		vuls := reportCursor("vul", bson.D{{Key: "severity", Value: " HIGH "}}, bson.D{}, bson.D{{Key: "severity", Value: "unknown"}}, bson.D{{Key: "severity", Value: "ungraded"}})
		mt.AddMockResponses(task, assets, vuls, reportCursor("dirscan_result"), task, reportCursor("report_versions.files"),
			mtest.CreateSuccessResponse()) // partial unique index for automatic versions
		queueReportUpload(mt)
		reader := NewReportDetailLogic(ctx, s)
		resp, err := reader.ReportDetail(&types.ReportDetailReq{TaskId: id.Hex()})
		require.NoError(mt, err)
		require.Zero(mt, resp.Code)
		data := resp.Data
		require.NotEmpty(mt, data.VersionId)
		require.Equal(mt, "current", data.Source)
		require.Equal(mt, "unverified", data.EvidenceState)
		require.Equal(mt, 3, data.VulStats["unknown"])
		require.Equal(mt, 1, data.VulStats["high"])
		require.Equal(mt, "image-A", data.Assets[0].Screenshot)
		projection := mt.GetAllStartedEvents()[1].Command.Lookup("projection").Document()
		require.EqualValues(mt, 1, projection.Lookup("screenshot").AsInt64())
		require.NotContains(mt, projection.String(), "body")
		file, chunk := capturedReport(mt)
		data.Assets[0].Authority = "record-B"
		queueReportRead(mt, file, chunk)
		readerResp, err := reader.ReportDetail(&types.ReportDetailReq{TaskId: id.Hex(), VersionId: data.VersionId})
		require.NoError(mt, err)
		require.Zero(mt, readerResp.Code)
		require.Equal(mt, "record-A", readerResp.Data.Assets[0].Authority)
		require.Equal(mt, data.VersionId, readerResp.Data.VersionId)
		queueReportRead(mt, file, chunk)
		buf, _, err := NewReportExportLogic(ctx, s).ReportExport(&types.ReportExportReq{VersionId: data.VersionId, TaskId: id.Hex()})
		require.NoError(mt, err)
		checkReportCell(mt.T, buf, "资产列表", "A2", "record-A")
		checkReportCell(mt.T, buf, "概览", "B10", data.VersionId)
		checkReportCell(mt.T, buf, "概览", "B5", "PARTIAL")
		checkReportCell(mt.T, buf, "概览", "A1", "台账参考版")
		for _, event := range mt.GetAllStartedEvents() {
			require.True(mt, strings.HasPrefix(event.Command.Lookup("find").StringValue(), "report_versions."))
		}
		mt.ClearEvents()
		mt.AddMockResponses(reportCursor("report_versions.files", bson.D{{Key: "n", Value: 1}}), reportCursor("report_versions.files", file))
		history := ReportHistory(ctx, s, types.ReportHistoryReq{TaskId: id.Hex(), Page: 1, PageSize: 10})
		require.Zero(mt, history.Code)
		require.EqualValues(mt, 1, history.Total)
		require.Equal(mt, data.VersionId, history.List[0].ID.Hex())
		require.Equal(mt, "owner", mt.GetAllStartedEvents()[1].Command.Lookup("filter", "metadata.owner").StringValue())
		mt.ClearEvents()
		other := context.WithValue(ctx, middleware.UserIdKey, "other")
		mt.AddMockResponses(reportCursor("report_versions.files"))
		denied, _ := NewReportDetailLogic(other, s).ReportDetail(&types.ReportDetailReq{VersionId: data.VersionId})
		require.Equal(mt, 404, denied.Code)
		require.Len(mt, mt.GetAllStartedEvents(), 1)
		filter := mt.GetAllStartedEvents()[0].Command.Lookup("filter")
		require.Equal(mt, "other", filter.Document().Lookup("metadata.owner").StringValue())
		require.Equal(mt, "task", filter.Document().Lookup("metadata.kind").StringValue())
	})
	mt.Run("partial reads and read-only tokens cannot publish", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		id := primitive.NewObjectID()
		task := reportCursor("maintask", bson.D{{Key: "_id", Value: id}})
		failed := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "read failure"})
		mt.AddMockResponses(task, reportCursor("asset", bson.D{{Key: "authority", Value: "one"}}), failed, reportCursor("dirscan_result"))
		req := &types.ReportDetailReq{TaskId: id.Hex(), Refresh: true}
		partial, _ := NewReportDetailLogic(ctx, s).ReportDetail(req)
		require.Zero(mt, partial.Code)
		require.Equal(mt, 1, partial.Data.AssetCount)
		require.Equal(mt, []string{"vuls"}, partial.Data.Unavailable)
		require.Empty(mt, partial.Data.VersionId)
		_, err := buildTaskXLSX(partial.Data)
		require.Error(mt, err)
		mt.AddMockResponses(task, reportCursor("asset"), reportCursor("vul"), reportCursor("dirscan_result"))
		pat := context.WithValue(ctx, middleware.TokenIdKey, "read-only")
		result, _ := NewReportDetailLogic(pat, s).ReportDetail(req)
		require.Zero(mt, result.Code)
		require.Empty(mt, result.Data.Unavailable)
		require.Empty(mt, result.Data.VersionId)
		for _, event := range mt.GetAllStartedEvents() {
			require.Equal(mt, "find", event.CommandName)
		}
	})
}
