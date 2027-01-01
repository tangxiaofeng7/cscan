package mcpbridge

import (
	"context"
	"time"

	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
)

type reportQuery struct {
	taskInput
	Version string `json:"versionId" jsonschema:"A version ID from list_report_versions for the same task."`
}

type reportSummary struct {
	Version     string `json:"versionId"`
	Generated   string `json:"generatedAt"`
	Source      string `json:"source"`
	Assets      int    `json:"assets"`
	Remediation int    `json:"remediation"`
	Directory   int    `json:"directory"`
}

func (v taskRead) reportRow(ctx context.Context, row model.ReportVersion) (reportSummary, error) {
	generated := storedTime(row.GeneratedAt)
	if !row.ValidHistoryMetadata() || row.Kind != "task" || row.Owner != caller(ctx).user.Hex() ||
		row.TaskID != v.task.Id.Hex() || generated == "" {
		return reportSummary{}, denied
	}
	return reportSummary{Version: row.ID.Hex(), Generated: generated, Source: row.Source,
		Assets: row.AssetCount, Remediation: row.VulCount, Directory: row.DirScanCount}, nil
}

func (v taskRead) versions(ctx context.Context, q taskPage) (results[reportSummary], error) {
	offset, size, err := q.bounds()
	if err != nil {
		return results[reportSummary]{}, err
	}
	reports := model.NewReportVersionModel(v.db, caller(ctx).user.Hex())
	rows, total, err := reports.History(ctx, "task", v.task.Id.Hex(), offset/size+1, size)
	if err != nil {
		return results[reportSummary]{}, readFailure(err)
	}
	out := results[reportSummary]{Total: total, List: make([]reportSummary, 0, len(rows))}
	for _, row := range rows {
		item, err := v.reportRow(ctx, row)
		if err != nil {
			return results[reportSummary]{}, err
		}
		out.List = append(out.List, item)
	}
	return out, nil
}

func (v taskRead) report(ctx context.Context, q reportQuery) (reportSummary, error) {
	id, ok := exactID(q.Version)
	if !ok {
		return reportSummary{}, denied
	}
	reports := model.NewReportVersionModel(v.db, caller(ctx).user.Hex())
	row, err := reports.TaskVersionMetadata(ctx, v.task.Id, id)
	if err != nil {
		return reportSummary{}, readFailure(err)
	}
	return v.reportRow(ctx, row)
}

type periodQuery struct {
	projectInput
	Start string `json:"start" jsonschema:"First UTC day (YYYY-MM-DD), inclusive."`
	End   string `json:"end" jsonschema:"Last UTC day (YYYY-MM-DD), inclusive. At most 366 days."`
}

type activityCounts struct {
	Total   int64 `json:"total"`
	Created int64 `json:"created"`
	Updated int64 `json:"updated"`
}

type projectActivity struct {
	Start     string         `json:"start"`
	End       string         `json:"end"`
	Inventory activityCounts `json:"inventory"`
	Tasks     activityCounts `json:"tasks"`
}

func (v orgRead) activity(ctx context.Context, _ projectInput) (projectActivity, error) {
	now := time.Now().UTC()
	return v.period(ctx, periodQuery{Start: now.AddDate(0, 0, -6).Format(time.DateOnly), End: now.Format(time.DateOnly)})
}

func (v orgRead) period(ctx context.Context, q periodQuery) (projectActivity, error) {
	start, e1 := time.Parse(time.DateOnly, q.Start)
	end, e2 := time.Parse(time.DateOnly, q.End)
	if e1 != nil || e2 != nil || end.Before(start) || !end.Before(start.AddDate(0, 0, 366)) {
		return projectActivity{}, denied
	}
	end = end.AddDate(0, 0, 1)
	inPeriod := func(t any) bson.M {
		return sumIf(bson.M{"$and": bson.A{
			bson.M{"$gte": bson.A{t, start}}, bson.M{"$lt": bson.A{t, end}},
		}})
	}
	counts := func(collection string, created any) (activityCounts, error) {
		return summarize[activityCounts](ctx, v.db.Collection(collection), v.owned(), bson.M{
			"_id": nil, "total": bson.M{"$sum": 1}, "created": inPeriod(created), "updated": inPeriod("$update_time"),
		})
	}
	assets, err := counts("asset", bson.M{"$ifNull": bson.A{"$first_seen_time", "$create_time"}})
	if err != nil {
		return projectActivity{}, err
	}
	tasks, err := counts("maintask", "$create_time")
	if err != nil {
		return projectActivity{}, err
	}
	return projectActivity{Start: q.Start, End: q.End, Inventory: assets, Tasks: tasks}, nil
}
