package model

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// ReportTasks includes archived tasks. Read neither the task configuration nor
// report bodies while browsing. The ID breaks ties between tasks created together.
func ReportTasks(ctx context.Context, db *mongo.Database, filter bson.M, page, size int) ([]MainTask, int64, error) {
	if page < 1 || size < 1 || size > 100 {
		return nil, 0, errors.New("invalid task report page")
	}
	tasks := db.Collection("maintask")
	total, err := tasks.CountDocuments(ctx, filter)
	if err != nil || total == 0 || int64(page-1) > total/int64(size) {
		return nil, total, err
	}
	opts := options.Find().SetProjection(bson.M{
		"name": 1, "status": 1, "create_time": 1, "end_time": 1, "archived": 1,
		"dispatch_generation": 1, "scan_summary": 1,
		"target": bson.M{"$substrCP": bson.A{"$target", 0, 240}},
	}).SetSort(bson.D{{Key: "create_time", Value: -1}, {Key: "_id", Value: -1}}).
		SetSkip(int64(page-1) * int64(size)).SetLimit(int64(size))
	cur, err := tasks.Find(ctx, filter, opts)
	if err != nil {
		return nil, 0, err
	}
	defer cur.Close(ctx)
	var items []MainTask
	err = cur.All(ctx, &items)
	return items, total, err
}

type ReportEvidenceSummary struct {
	TaskID          primitive.ObjectID `bson:"task_id"`
	EndTime         time.Time          `bson:"end_time"`
	Generation      string             `bson:"generation"`
	Reconciled      bool               `bson:"reconciled"`
	Assets          *int               `bson:"assets"`
	Vulnerabilities *int               `bson:"vulnerabilities"`
	Directories     *int               `bson:"directories"`
	Conclusion      string             `bson:"conclusion"`
}

// An old capture for the same task must not make a rerun look exportable.
func ReportEvidenceForTasks(ctx context.Context, db *mongo.Database, tasks []MainTask) (map[primitive.ObjectID]ReportEvidenceSummary, error) {
	keys := make([]string, 0, len(tasks))
	byKey := make(map[string]*MainTask)
	for i := range tasks {
		if key := evidenceKey(&tasks[i]); key != "" {
			keys = append(keys, key)
			byKey[key] = &tasks[i]
		}
	}
	if len(keys) == 0 {
		return nil, nil
	}
	cur, err := db.Collection(taskEvidenceBucket+".files").Find(ctx, bson.M{"_id": bson.M{"$in": keys}},
		options.Find().SetProjection(bson.M{"metadata": 1}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	result := make(map[primitive.ObjectID]ReportEvidenceSummary)
	for cur.Next(ctx) {
		var file struct {
			Key  string                `bson:"_id"`
			Meta ReportEvidenceSummary `bson:"metadata"`
		}
		if cur.Decode(&file) != nil {
			continue
		}
		task, m := byKey[file.Key], file.Meta
		if task == nil || m.TaskID != task.Id || !m.EndTime.Equal(*task.EndTime) || m.Generation != task.DispatchGeneration ||
			!m.Reconciled || !consistentReportSummary(task, m.Conclusion) || m.Assets == nil || m.Vulnerabilities == nil ||
			*m.Assets < 0 || *m.Vulnerabilities < 0 || (m.Directories != nil && *m.Directories < 0) {
			continue
		}
		if s := task.ScanSummary; s == nil || s.Outcome != task.Status || s.Assets != *m.Assets || s.Vulnerabilities != *m.Vulnerabilities {
			continue
		}
		result[task.Id] = m
	}
	return result, cur.Err()
}

// LatestTaskReports serves accounts without task-list access. Select their
// latest file per task before filtering, counting and paging. An older matching
// name or status must not resurrect a superseded report.
func (m *ReportVersionModel) LatestTaskReports(ctx context.Context, filter bson.M, page, size int) ([]ReportVersion, int64, error) {
	if strings.TrimSpace(m.owner) == "" || page < 1 || size < 1 || size > 100 {
		return nil, 0, errors.New("invalid task report request")
	}
	owner := m.filter("task", "")
	owner["metadata.task_id"] = primitive.Regex{Pattern: "^[0-9a-fA-F]{24}$"}
	pipeline := bson.A{
		bson.M{"$match": owner},
		bson.M{"$sort": latestReportFirst},
		bson.M{"$project": bson.M{"metadata": 1, "uploadDate": 1}},
		bson.M{"$group": bson.M{
			"_id":    bson.M{"$convert": bson.M{"input": "$metadata.task_id", "to": "objectId", "onError": nil}},
			"latest": bson.M{"$first": "$$ROOT"},
		}},
		bson.M{"$match": bson.M{"_id": bson.M{"$nin": bson.A{nil, primitive.NilObjectID}}}},
		bson.M{"$replaceWith": "$latest"},
		bson.M{"$match": filter},
		bson.M{"$sort": latestReportFirst},
		bson.M{"$facet": bson.M{
			"count": bson.A{bson.M{"$count": "total"}},
			"rows":  bson.A{bson.M{"$skip": int64(page-1) * int64(size)}, bson.M{"$limit": size}},
		}},
	}
	cur, err := m.files().Aggregate(ctx, pipeline, options.Aggregate().SetAllowDiskUse(true))
	if err != nil {
		return nil, 0, err
	}
	defer cur.Close(ctx)
	var batch struct {
		Count []struct{ Total int64 } `bson:"count"`
		Rows  []bson.Raw              `bson:"rows"`
	}
	if !cur.Next(ctx) {
		return nil, 0, cur.Err()
	}
	if err := cur.Decode(&batch); err != nil || len(batch.Count) == 0 {
		return nil, 0, err
	}
	items := make([]ReportVersion, 0, len(batch.Rows))
	for _, raw := range batch.Rows {
		row, err := m.identify(raw, "task", "", primitive.NilObjectID)
		if err != nil || !row.ValidHistoryMetadata() {
			row = ReportVersion{Invalid: true}
		}
		items = append(items, row)
	}
	return items, batch.Count[0].Total, nil
}
