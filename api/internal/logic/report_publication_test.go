package logic

import (
	"bytes"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/xuri/excelize/v2"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestReportWorkbookDimensions(t *testing.T) {
	_, task := taskVersionFixture()
	task.DirScans = make([]types.ReportDirScan, 105)
	task.DirScanCount = len(task.DirScans)
	task.DirScans[104].Title = "last entry"
	raw, err := buildTaskXLSX(&task)
	require.NoError(t, err)
	period := periodicSample()
	weekly, err := buildPeriodicXLSX(&period)
	require.NoError(t, err)
	for _, sample := range []struct {
		data  []byte
		sheet string
		want  string
	}{
		{raw, "目录扫描", "A1:H106"},
		{weekly, "本期新增严重及高危前 10", "A1:F2"},
		{weekly, "概览", "A1:B20"},
	} {
		f, err := excelize.OpenReader(bytes.NewReader(sample.data))
		require.NoError(t, err)
		dim, err := f.GetSheetDimension(sample.sheet)
		require.NoError(t, err)
		require.Equal(t, sample.want, dim)
		require.NoError(t, f.Close())
	}
}

func TestReportLongTargetList(t *testing.T) {
	_, data := taskVersionFixture()
	targets := make([]string, 2000)
	for i := range targets {
		targets[i] = fmt.Sprintf("sample-%04d.example.invalid", i)
	}
	targets[1999] = targets[0]
	data.Target = strings.Join(targets, "\r\n") + "\r\n"
	buf, err := buildTaskXLSX(&data)
	require.NoError(t, err)
	checkReportCell(t, buf, "概览", "B4", "共 2000 条，详见「扫描目标」工作表")
	checkReportCell(t, buf, "概览", "B10", data.VersionId)
	f, err := excelize.OpenReader(bytes.NewReader(buf))
	require.NoError(t, err)
	defer f.Close()
	rows, err := f.GetRows("扫描目标")
	require.NoError(t, err)
	dimension, err := f.GetSheetDimension("扫描目标")
	require.NoError(t, err)
	require.Equal(t, "A1:A2001", dimension)
	require.Len(t, rows, len(targets)+1)
	for i, target := range targets {
		require.Equal(t, []string{target}, rows[i+1])
	}
	data.Target = strings.Join(targets[:2], "\n")
	buf, err = buildTaskXLSX(&data)
	require.NoError(t, err)
	checkReportCell(t, buf, "概览", "B4", data.Target)
}

func TestReportRankingsAndAbsentPorts(t *testing.T) {
	assets := []model.Asset{{Port: 0}, {Port: -1}}
	var ports, names []types.StatItem
	for i := 1; i <= 14; i++ {
		key := fmt.Sprintf("group-%02d", i)
		assets = append(assets, model.Asset{Port: i, App: []string{key}, Service: key})
		if i <= 10 {
			ports = append(ports, types.StatItem{Name: strconv.Itoa(i), Count: 1})
			names = append(names, types.StatItem{Name: key, Count: 1})
		}
	}
	for range 10 {
		var data types.ReportData
		setReportAssets(&data, assets)
		require.Equal(t, len(assets), data.AssetCount)
		require.Len(t, data.Assets, len(assets))
		require.Equal(t, -1, data.Assets[1].Port)
		require.Equal(t, ports, data.TopPorts)
		require.Equal(t, names, data.TopServices)
		require.Equal(t, names, data.TopApps)
	}
	var small types.ReportData
	setReportAssets(&small, assets[:3])
	require.Equal(t, ports[:1], small.TopPorts)
}

func TestReportAutomaticRevisionConflict(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("stale initial reads converge on the committed upload", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		id := primitive.NewObjectID()
		task := reportCursor("maintask", bson.D{{Key: "_id", Value: id}, {Key: "status", Value: "SUCCESS"}})
		reader := NewReportDetailLogic(ctx, s)
		load := func(refresh bool) {
			mt.AddMockResponses(task, reportCursor("asset"), reportCursor("vul"), reportCursor("dirscan_result"), task)
			if !refresh {
				// All eight readers see the same empty history before publication.
				mt.AddMockResponses(reportCursor("report_versions.files"), mtest.CreateSuccessResponse())
			}
		}
		load(false)
		queueReportUpload(mt)
		first, err := reader.preview(&types.ReportDetailReq{TaskId: id.Hex()})
		require.NoError(mt, err)
		require.NotEmpty(mt, first.VersionId)
		index := mt.GetAllStartedEvents()[6].Command.Lookup("indexes", "0").Document()
		require.True(mt, index.Lookup("unique").Boolean())
		require.True(mt, index.Lookup("partialFilterExpression", "metadata.auto_revision", "$exists").Boolean())
		for _, k := range []string{"metadata.owner", "metadata.task_id", "metadata.auto_revision"} {
			require.EqualValues(mt, 1, index.Lookup("key", k).AsInt64())
		}
		file, chunk := capturedReport(mt)
		for range 7 {
			load(false)
			mt.AddMockResponses(reportCursor("report_versions.files", file), mtest.CreateSuccessResponse(),
				mtest.CreateWriteErrorsResponse(mtest.WriteError{Code: 11000, Message: "E11000 duplicate key error index: report_auto_revision dup key"}),
				mtest.CreateSuccessResponse(), reportCursor("report_versions.files", file))
			queueReportRead(mt, file, chunk)
			reused, err := reader.preview(&types.ReportDetailReq{TaskId: id.Hex()})
			require.NoError(mt, err)
			require.Equal(mt, first.VersionId, reused.VersionId)
			require.Equal(mt, contentMatched, reused.ContentCheck)
			events := mt.GetAllStartedEvents()
			loser := events[9].Command.Lookup("documents", "0", "_id").ObjectID()
			require.NotEqual(mt, first.VersionId, loser.Hex())
			require.Equal(mt, "report_versions.chunks", events[10].Command.Lookup("delete").StringValue())
			require.Equal(mt, loser, events[10].Command.Lookup("deletes", "0", "q", "files_id").ObjectID())
			filter := events[11].Command.Lookup("filter").Document()
			require.Equal(mt, "owner", filter.Lookup("metadata.owner").StringValue())
			require.Equal(mt, id.Hex(), filter.Lookup("metadata.task_id").StringValue())
			require.Equal(mt, first.Revision, filter.Lookup("metadata.auto_revision").StringValue())
			mt.ClearEvents()
		}
		seen := map[string]bool{first.VersionId: true}
		for range 2 {
			load(true)
			queueReportUpload(mt)
			fresh, err := reader.preview(&types.ReportDetailReq{TaskId: id.Hex(), Refresh: true})
			require.NoError(mt, err)
			require.NotEmpty(mt, fresh.VersionId)
			require.False(mt, seen[fresh.VersionId])
			seen[fresh.VersionId] = true
			manual, _ := capturedReport(mt)
			raw, err := bson.Marshal(manual)
			require.NoError(mt, err)
			require.Zero(mt, bson.Raw(raw).Lookup("metadata", "auto_revision").Type)
		}
	})
}

func TestReportLogPrivacy(t *testing.T) {
	const marker = "synthetic-database-private-text"
	var logs bytes.Buffer
	original := logx.Reset()
	defer logx.SetWriter(original)
	logx.SetWriter(logx.NewWriter(&logs))

	code, msg := ReportErrorStatus(errors.New(marker))
	require.Equal(t, 500, code)
	require.NotContains(t, msg, marker)
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("read and write failures", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: marker})
		mt.AddMockResponses(failure, failure, failure)
		data := NewReportDetailLogic(ctx, s).ledger(&model.MainTask{Id: primitive.NewObjectID()}, true)
		require.Len(mt, data.Unavailable, 3)

		mt.AddMockResponses(failure, failure, failure)
		start := time.Date(2025, 1, 1, 0, 0, 0, 0, reportLocation)
		counters := NewReportPeriodicGenerateLogic(ctx, s).compareCounters(start, start.AddDate(0, 0, 1), false)
		require.Len(mt, counters.missing, 3)

		mt.AddMockResponses(failure)
		require.Equal(mt, 500, ReportCertAlerts(ctx, s).Code)
		meta, payload := taskVersionFixture()
		mt.AddMockResponses(failure)
		require.Error(mt, saveReport(ctx, s, &payload.ReportVersionInfo, meta, &payload))
	})
	for _, operation := range []string{"report operation", "report assets", "report vulnerabilities", "report directories",
		"report newAssets", "report fixed", "report newVulns", "certificate reminders", "report version save"} {
		require.Contains(t, logs.String(), operation)
	}
	require.NotContains(t, logs.String(), marker)
}
