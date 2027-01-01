package logic

import (
	"encoding/json"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func taskVersionFixture() (model.ReportVersion, types.ReportData) {
	meta := model.ReportVersion{
		ID: primitive.NewObjectID(), Kind: taskReportKind, Owner: "owner",
		GeneratedAt: "2026-12-24 16:30:00", Source: "current",
		TaskID: primitive.NewObjectID().Hex(), TaskName: "参考版", Status: "SUCCESS",
	}
	return meta, types.ReportData{
		ReportVersionInfo: types.ReportVersionInfo{VersionId: meta.ID.Hex(), GeneratedAt: meta.GeneratedAt, Source: meta.Source},
		TaskId:            meta.TaskID, TaskName: meta.TaskName, Status: meta.Status,
	}
}

func versionRow(id primitive.ObjectID, meta any) bson.D {
	return bson.D{{Key: "_id", Value: id}, {Key: "metadata", Value: meta}}
}

func TestReportHistoryRedaction(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("retain page slots without exposing malformed rows", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		first, _ := taskVersionFixture()
		last := first
		last.ID = primitive.NewObjectID()
		sensitive := first
		sensitive.ID, sensitive.TaskName, sensitive.AssetCount = primitive.NewObjectID(), "私有标题", 999
		rows := []bson.D{versionRow(first.ID, first), versionRow(primitive.NewObjectID(), sensitive)}
		for _, mutate := range []func(*model.ReportVersion){
			func(m *model.ReportVersion) { m.Owner = "other" },
			func(m *model.ReportVersion) { m.Kind = "unknown" },
			func(m *model.ReportVersion) { m.Source = "" },
			func(m *model.ReportVersion) { m.TaskID = primitive.NewObjectID().Hex() },
			func(m *model.ReportVersion) { m.GeneratedAt = "" },
			func(m *model.ReportVersion) { m.AssetCount = -1 },
		} {
			bad := sensitive
			mutate(&bad)
			rows = append(rows, versionRow(bad.ID, bad))
		}
		rows = append(rows, versionRow(sensitive.ID, bson.M{"owner": "owner", "version_id": sensitive.ID, "task_name": bson.A{"私有标题"}}),
			versionRow(last.ID, last))
		mt.AddMockResponses(reportCursor("report_versions.files", bson.D{{Key: "n", Value: len(rows)}}),
			reportCursor("report_versions.files", rows...))
		resp := ReportHistory(ctx, s, types.ReportHistoryReq{TaskId: first.TaskID})
		require.Zero(mt, resp.Code)
		require.EqualValues(mt, len(rows), resp.Total)
		require.Len(mt, resp.List, len(rows))
		require.Equal(mt, first, resp.List[0])
		require.Equal(mt, last, resp.List[len(rows)-1])
		for _, row := range resp.List[1 : len(rows)-1] {
			require.Equal(mt, model.ReportVersion{Invalid: true}, row)
			raw, err := json.Marshal(row)
			require.NoError(mt, err)
			require.Equal(mt, `{"invalid":true}`, string(raw))
		}
		raw, err := json.Marshal(resp)
		require.NoError(mt, err)
		require.NotContains(mt, string(raw), "私有标题")
		require.NotContains(mt, string(raw), sensitive.ID.Hex())
		require.NotContains(mt, string(raw), "owner")
		require.Len(mt, mt.GetAllStartedEvents(), 2)
	})
}

func TestReportVersionSelection(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name string
		edit func(*model.ReportVersion, *primitive.ObjectID)
		code int
	}{
		{"different requested ID", func(m *model.ReportVersion, id *primitive.ObjectID) { *id = primitive.NewObjectID() }, 409},
		{"different metadata ID", func(m *model.ReportVersion, id *primitive.ObjectID) { m.ID = primitive.NewObjectID() }, 409},
		{"different account", func(m *model.ReportVersion, id *primitive.ObjectID) { m.Owner = "other" }, 404},
		{"different kind", func(m *model.ReportVersion, id *primitive.ObjectID) { m.Kind = periodicReportKind }, 409},
		{"different task", func(m *model.ReportVersion, id *primitive.ObjectID) { m.TaskID = primitive.NewObjectID().Hex() }, 409},
		{"missing source", func(m *model.ReportVersion, id *primitive.ObjectID) { m.Source = "" }, 409},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, s := setupReportMock(mt)
			meta, _ := taskVersionFixture()
			requested, actual, taskID := meta.ID, meta.ID, meta.TaskID
			tc.edit(&meta, &requested)
			mt.AddMockResponses(reportCursor("report_versions.files", versionRow(actual, meta)))
			data, err := readTaskVersion(ctx, s, taskID, requested)
			require.Nil(mt, data)
			require.Error(mt, err)
			require.NotErrorIs(mt, err, mongo.ErrNoDocuments)
			status, _ := ReportErrorStatus(err)
			require.Equal(mt, tc.code, status)
			require.Len(mt, mt.GetAllStartedEvents(), 1)
		})
	}
	mt.Run("implicit latest refuses cross-account metadata without regeneration", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		meta, _ := taskVersionFixture()
		meta.Owner = "other"
		mt.AddMockResponses(reportCursor("report_versions.files", versionRow(meta.ID, meta)))
		_, err := readTaskVersion(ctx, s, meta.TaskID, primitive.NilObjectID)
		require.ErrorIs(mt, err, model.ErrReportOwnerMismatch)
		require.NotErrorIs(mt, err, mongo.ErrNoDocuments)
	})
	mt.Run("GridFS cannot substitute a file after the account-scoped lookup", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		meta, data := taskVersionFixture()
		queueReportUpload(mt)
		require.NoError(mt, reportStore(ctx, s).Insert(ctx, meta, &data))
		file, chunk := capturedReport(mt)
		for _, change := range []string{"owner", "source", "id"} {
			other := append(bson.D(nil), file...)
			replaced := meta
			for i, el := range other {
				if el.Key == "metadata" && change != "id" {
					if change == "owner" {
						replaced.Owner = "other"
					} else {
						replaced.Source = "execution"
					}
					other[i].Value = replaced
				}
				if el.Key == "_id" && change == "id" {
					other[i].Value = primitive.NewObjectID()
				}
			}
			mt.AddMockResponses(reportCursor("report_versions.files", file),
				reportCursor("report_versions.files", other), reportCursor("report_versions.chunks", chunk))
			resp, err := NewReportDetailLogic(ctx, s).ReportDetail(&types.ReportDetailReq{VersionId: data.VersionId})
			require.NoError(mt, err)
			require.Nil(mt, resp.Data)
			if change == "owner" {
				require.Equal(mt, 404, resp.Code)
			} else {
				require.Equal(mt, 409, resp.Code)
			}
			mt.ClearMockResponses()
		}
	})
}

func TestReportVersionBodyIdentity(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name string
		edit func(*types.ReportData)
	}{
		{"version", func(d *types.ReportData) { d.VersionId = primitive.NewObjectID().Hex() }},
		{"generatedAt", func(d *types.ReportData) { d.GeneratedAt = "2026-12-25 10:00:00" }},
		{"missing source", func(d *types.ReportData) { d.Source = "" }},
		{"different source", func(d *types.ReportData) {
			d.Source, d.EvidenceState, d.EvidenceAt = "execution", "captured", d.GeneratedAt
		}},
		{"inconsistent evidence", func(d *types.ReportData) { d.EvidenceState = "captured" }},
		{"different task", func(d *types.ReportData) { d.TaskId = primitive.NewObjectID().Hex() }},
		{"different status", func(d *types.ReportData) { d.Status = "PARTIAL" }},
		{"different name", func(d *types.ReportData) { d.TaskName = "私有标题" }},
		{"different summary", func(d *types.ReportData) { d.AssetCount, d.Assets = 1, []types.ReportAsset{{}} }},
		{"different body length", func(d *types.ReportData) { d.Vuls = []types.ReportVul{{}} }},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			ctx, s := setupReportMock(mt)
			meta, data := taskVersionFixture()
			tc.edit(&data)
			queueReportUpload(mt)
			require.NoError(mt, reportStore(ctx, s).Insert(ctx, meta, &data))
			file, chunk := capturedReport(mt)
			queueReportRead(mt, file, chunk)
			resp, err := NewReportDetailLogic(ctx, s).ReportDetail(&types.ReportDetailReq{VersionId: meta.ID.Hex()})
			require.NoError(mt, err)
			require.Nil(mt, resp.Data)
			require.Equal(mt, 409, resp.Code)
			require.Len(mt, mt.GetAllStartedEvents(), 3)
			queueReportRead(mt, file, chunk)
			buf, _, err := NewReportExportLogic(ctx, s).ReportExport(&types.ReportExportReq{VersionId: meta.ID.Hex()})
			require.Error(mt, err)
			require.Empty(mt, buf)
			status, _ := ReportErrorStatus(err)
			require.Equal(mt, 409, status)
		})
	}
	mt.Run("original current version without evidence state stays readable", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		meta, data := taskVersionFixture()
		queueReportUpload(mt)
		require.NoError(mt, reportStore(ctx, s).Insert(ctx, meta, &data))
		file, chunk := capturedReport(mt)
		queueReportRead(mt, file, chunk)
		read, err := readTaskVersion(ctx, s, "", meta.ID)
		require.NoError(mt, err)
		data.ContentCheck = "matched"
		require.Equal(mt, &data, read)
	})
	mt.Run("period and both inclusive dates bind to the stored metadata", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		meta := model.ReportVersion{
			ID: primitive.NewObjectID(), Kind: periodicReportKind, Source: "current",
			GeneratedAt: "2026-12-24 16:30:00", Period: "weekly", Start: "2026-12-17", End: "2026-12-23",
		}
		for _, mutate := range []func(*types.ReportPeriodicData){
			func(d *types.ReportPeriodicData) { d.Period = "daily" },
			func(d *types.ReportPeriodicData) { d.Start = "2026-12-18" },
			func(d *types.ReportPeriodicData) { d.End = "2026-12-24" },
		} {
			data := types.ReportPeriodicData{
				ReportVersionInfo: types.ReportVersionInfo{VersionId: meta.ID.Hex(), Source: meta.Source, GeneratedAt: meta.GeneratedAt},
				Period:            meta.Period, Start: meta.Start, End: meta.End,
			}
			mutate(&data)
			queueReportUpload(mt)
			require.NoError(mt, reportStore(ctx, s).Insert(ctx, meta, &data))
			file, chunk := capturedReport(mt)
			queueReportRead(mt, file, chunk)
			got, err := readPeriodicVersion(ctx, s, meta.ID.Hex(), "", "")
			require.Nil(mt, got)
			require.Error(mt, err)
			status, _ := ReportErrorStatus(err)
			require.Equal(mt, 409, status)
		}
	})
}

func TestReportVersionContentErrors(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("bad data and unavailable storage have distinct errors", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		meta, _ := taskVersionFixture()
		queueReportUpload(mt)
		require.NoError(mt, reportStore(ctx, s).Insert(ctx, meta, bson.M{"taskId": 1234}))
		file, chunk := capturedReport(mt)
		found := reportCursor("report_versions.files", file)
		for _, tc := range []struct {
			replies []bson.D
			code    int
		}{
			{[]bson.D{found, found, reportCursor("report_versions.chunks", chunk)}, 409},
			{[]bson.D{found, found, reportCursor("report_versions.chunks")}, 409},
			{[]bson.D{found, reportCursor("report_versions.files")}, 409},
			{[]bson.D{found, mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "storage unavailable"})}, 500},
		} {
			mt.AddMockResponses(tc.replies...)
			data, err := readTaskVersion(ctx, s, meta.TaskID, primitive.NilObjectID)
			require.Nil(mt, data)
			require.Error(mt, err)
			require.NotErrorIs(mt, err, mongo.ErrNoDocuments)
			status, _ := ReportErrorStatus(err)
			require.Equal(mt, tc.code, status)
			mt.ClearMockResponses()
		}
	})
}
