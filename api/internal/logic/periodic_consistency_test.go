package logic

import (
	"encoding/json"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func periodicSample() types.ReportPeriodicData {
	return types.ReportPeriodicData{
		ReportVersionInfo: types.ReportVersionInfo{VersionId: primitive.NewObjectID().Hex(), GeneratedAt: "2026-03-01 12:00:00", Source: "current"},
		Period:            "weekly", Start: "2026-02-22", End: "2026-02-28", PrevStart: "2026-02-15", PrevEnd: "2026-02-21",
		NewVulns: 2, NewVulnsBySeverity: types.ReportPeriodicSeverityStat{High: 1, Low: 1},
		TopItems: []types.ReportPeriodicItem{{Severity: "high", RefType: "vul", CreateTime: "2026-02-26 00:00:00"}},
	}
}

func TestPeriodicHistoricalCounts(t *testing.T) {
	for _, field := range []string{"newVulns", "newAssets", "fixed", "newVulnsBySeverity"} {
		t.Run(field, func(t *testing.T) {
			d := periodicSample()
			d.NewVulns, d.NewVulnsBySeverity, d.TopItems = 0, types.ReportPeriodicSeverityStat{}, nil
			raw, err := json.Marshal(d)
			require.NoError(t, err)
			var saved storedPeriod
			require.NoError(t, json.Unmarshal(raw, &saved))
			require.NotNil(t, saved.TopItems)
			var body map[string]any
			require.NoError(t, json.Unmarshal(raw, &body))
			for _, missing := range []bool{true, false} {
				if missing {
					delete(body, field)
				} else {
					body[field] = nil
				}
				raw, err = json.Marshal(body)
				require.NoError(t, err)
				require.ErrorIs(t, json.Unmarshal(raw, &saved), model.ErrReportVersionMismatch)
			}
		})
	}
}

func TestPeriodicTimeInWorkbook(t *testing.T) {
	d := periodicSample()
	d.PrevStart, d.PrevEnd = "", ""
	d.TopItems[0].CreateTime = "2026-02-21T16:00:00Z"
	buf, err := buildPeriodicXLSX(&d)
	require.NoError(t, err)
	checkReportCell(t, buf, "概览", "B3", "未记录")
	for _, cell := range []string{"B13", "B14", "B15"} {
		checkReportCell(t, buf, "概览", cell, "未记录")
	}
	checkReportCell(t, buf, "本期新增严重及高危前 10", "E2", "2026-02-22 00:00:00")
	require.Equal(t, "2026-02-21T16:00:00Z", d.TopItems[0].CreateTime)
}

func TestPeriodicHistoricalComparison(t *testing.T) {
	data := periodicSample()
	raw, err := json.Marshal(data)
	require.NoError(t, err)
	var row map[string]any
	require.NoError(t, json.Unmarshal(raw, &row))
	var stored storedPeriod
	for _, trend := range []any{nil, map[string]any{"fixedDelta": 0}} {
		row["trend"] = trend
		raw, err := json.Marshal(row)
		require.NoError(t, err)
		require.ErrorIs(t, json.Unmarshal(raw, &stored), model.ErrReportVersionMismatch)
	}
	delete(row, "trend")
	delete(row, "prevStart")
	delete(row, "prevEnd")
	raw, err = json.Marshal(row)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &stored))
}

func TestPeriodicConsistency(t *testing.T) {
	for name, mutate := range map[string]func(*types.ReportPeriodicData){
		"total":           func(d *types.ReportPeriodicData) { d.NewVulns = 3 },
		"negative":        func(d *types.ReportPeriodicData) { d.Fixed = -1 },
		"bad group":       func(d *types.ReportPeriodicData) { d.NewVulnsBySeverity.Low = -1; d.NewVulnsBySeverity.High = 3 },
		"other severity":  func(d *types.ReportPeriodicData) { d.TopItems[0].Severity = "low" },
		"unmatched":       func(d *types.ReportPeriodicData) { d.TopItems[0].Severity = "critical" },
		"not a risk":      func(d *types.ReportPeriodicData) { d.TopItems[0].RefType = "cert" },
		"wrong date":      func(d *types.ReportPeriodicData) { d.TopItems[0].CreateTime = "2026-03-01 00:00:00" },
		"missing date":    func(d *types.ReportPeriodicData) { d.TopItems[0].CreateTime = "" },
		"date invalid":    func(d *types.ReportPeriodicData) { d.TopItems[0].CreateTime = "2026-02-29 23:59:59" },
		"previous period": func(d *types.ReportPeriodicData) { d.PrevEnd = d.Start },
		"wrong period":    func(d *types.ReportPeriodicData) { d.Period = "daily" },
		"bad cutoff":      func(d *types.ReportPeriodicData) { d.End = "2026-02-29" },
		"unknown read":    func(d *types.ReportPeriodicData) { d.ReadConsistency = "unknown" },
		"eleven": func(d *types.ReportPeriodicData) {
			d.NewVulns = 12
			d.NewVulnsBySeverity.High = 11
			for range 10 {
				d.TopItems = append(d.TopItems, d.TopItems[0])
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			data := periodicSample()
			mutate(&data)
			book, err := buildPeriodicXLSX(&data)
			require.Error(t, err)
			require.Empty(t, book)
		})
	}
}

func TestPeriodicHistoricalFields(t *testing.T) {
	for _, input := range []string{
		`{"newAssets":"1"}`,
		`{"newAssets":0,"fixed":0,"newVulns":0,"newVulnsBySeverity":{},"readConsistency":null}`,
		`{"newAssets":0,"fixed":0,"newVulns":0,"newVulnsBySeverity":{"high":null}}`,
		`{"newAssets":0,"fixed":0,"newVulns":0,"newVulnsBySeverity":{"unrecognized":0}}`,
		`{"newAssets":0,"fixed":0,"newVulns":0,"newVulnsBySeverity":{},"topItems":{}}`,
	} {
		var stored storedPeriod
		require.Error(t, json.Unmarshal([]byte(input), &stored))
	}
}
func TestPeriodicConsistencyHistorical(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("inconsistent but unchanged historical version", func(mt *mtest.T) {
		ctx, s := setupReportMock(mt)
		d := periodicSample()
		d.NewVulns = 0
		d.NewVulnsBySeverity = types.ReportPeriodicSeverityStat{}
		id, err := primitive.ObjectIDFromHex(d.VersionId)
		require.NoError(mt, err)
		meta := model.ReportVersion{ID: id, GeneratedAt: d.GeneratedAt, Source: d.Source, Kind: periodicReportKind, Period: d.Period, Start: d.Start, End: d.End}
		queueReportUpload(mt)
		require.NoError(mt, reportStore(ctx, s).Insert(ctx, meta, &d))
		file, chunk := capturedReport(mt)
		queueReportRead(mt, file, chunk)
		_, err = readPeriodicVersion(ctx, s, id.Hex(), "", "")
		code, _ := ReportErrorStatus(err)
		require.Equal(mt, 409, code)
		queueReportRead(mt, file, chunk)
		book, _, err := NewReportPeriodicExportLogic(ctx, s).PeriodicExport(&types.ReportPeriodicExportReq{VersionId: id.Hex()})
		require.Error(mt, err)
		require.Empty(mt, book)
	})
}
