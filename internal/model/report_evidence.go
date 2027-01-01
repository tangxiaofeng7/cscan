package model

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/gridfs"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Execution evidence is independent of the versions saved by individual users.
// Its payload is a projection of the retained report fields, never a task config,
// HTTP request/response, credential, remediation note or full asset document.
const taskEvidenceBucket = "task_report_evidence"

type TaskReportEvidence struct {
	Key, Name, Target, Status string
	CreatedAt, EndedAt        time.Time
	Assets                    []Asset
	Vuls                      []Vul
	Dirs                      []DirScanResult
	Reconciled                bool
	Conclusion                string
}

// A rerun can reuse the same main task ID. An edit after completion must not
// invalidate the original evidence, so update_time is deliberately not a key.
func evidenceKey(task *MainTask) string {
	if task == nil || task.Id.IsZero() || task.EndTime == nil || task.EndTime.IsZero() ||
		(task.Status != TaskStatusSuccess && task.Status != TaskStatusPartial) {
		return ""
	}
	return fmt.Sprintf("%s/%d/%s", task.Id.Hex(), task.EndTime.UnixMilli(), task.DispatchGeneration)
}

// Older records can carry either an ObjectID or a task UUID and a child suffix.
// Never select unrelated records whose task field is empty.
func ReportTaskFilter(field string, task *MainTask) bson.M {
	keys := []string{task.Id.Hex()}
	if task.TaskId != "" && task.TaskId != keys[0] {
		keys = append(keys, task.TaskId)
	}
	conditions := bson.A{}
	for _, key := range keys {
		conditions = append(conditions, bson.M{field: key}, bson.M{field: bson.M{"$regex": "^" + regexp.QuoteMeta(key) + "-[0-9]+$"}})
	}
	return bson.M{"$or": conditions}
}

func evidenceStart(task *MainTask) *time.Time {
	start := task.DispatchCreateTime
	if start == nil || start.IsZero() {
		start = task.StartTime
	}
	if start == nil || start.IsZero() || task.EndTime == nil || start.After(*task.EndTime) {
		return nil
	}
	if task.DispatchIntent == DispatchIntentResume && task.ReportStartTime != nil {
		if task.ReportStartTime.IsZero() || task.ReportStartTime.After(*start) {
			return nil
		}
		return task.ReportStartTime
	}
	return start
}

// Multiple executions may have written to the same mutable row. Bound each
// observation to this execution and exclude rows modified after completion.
func evidenceWindow(task *MainTask, field string, times ...string) bson.M {
	filter := ReportTaskFilter(field, task)
	start := evidenceStart(task)
	if start == nil {
		// No reliable lower bound. A task ID alone cannot prove the execution.
		return bson.M{"_id": bson.M{"$in": bson.A{}}}
	}
	observations := bson.A{}
	for _, name := range times {
		observations = append(observations, bson.M{name: bson.M{"$gte": *start, "$lte": *task.EndTime}})
	}
	return bson.M{"$and": bson.A{filter, bson.M{"$or": observations},
		bson.M{"update_time": bson.M{"$not": bson.M{"$gt": *task.EndTime}}}}}
}

func evidenceRows(ctx context.Context, db *mongo.Database, name string, filter, fields bson.M, dst any) error {
	cur, err := db.Collection(name).Find(ctx, filter, options.Find().SetProjection(fields).SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	return cur.All(ctx, dst)
}

func (e *TaskReportEvidence) reconcile(task *MainTask) {
	e.Conclusion = VulnerabilityConclusionNotEvaluated
	s := task.ScanSummary
	e.Reconciled = s != nil && s.Outcome == task.Status &&
		(task.Status == TaskStatusPartial || consistentSuccess(s)) &&
		s.Assets == len(e.Assets) && s.Vulnerabilities == len(e.Vuls) && evidenceStart(task) != nil
	if !e.Reconciled {
		return
	}
	switch {
	case len(e.Vuls) > 0:
		e.Conclusion = VulnerabilityConclusionFindings
	case s.VulnerabilityConclusion == VulnerabilityConclusionFindings:
		e.Reconciled = false
	case task.Status == TaskStatusSuccess && s.VulnerabilityConclusion == VulnerabilityConclusionNoFindings && HasRiskAssessmentEvidence(s):
		e.Conclusion = VulnerabilityConclusionNoFindings
	case s.VulnerabilityConclusion == VulnerabilityConclusionPartiallyEvaluated || (task.Status == TaskStatusPartial && HasRiskAssessmentEvidence(s)):
		e.Conclusion = VulnerabilityConclusionPartiallyEvaluated
	}
}

// CaptureTaskReportEvidence runs after the terminal task write, independently
// of the request to view a report. Never reconstruct a missing capture on read.
func CaptureTaskReportEvidence(ctx context.Context, db *mongo.Database, taskID, generation string) error {
	id, err := primitive.ObjectIDFromHex(taskID)
	if err != nil {
		return err
	}
	tasks := db.Collection("maintask")
	var task MainTask
	fields := bson.M{"name": 1, "target": 1, "task_id": 1, "status": 1, "dispatch_generation": 1,
		"dispatch_intent": 1, "report_start_time": 1,
		"dispatch_create_time": 1, "start_time": 1, "end_time": 1, "create_time": 1, "update_time": 1, "scan_summary": 1}
	if err := tasks.FindOne(ctx, bson.M{"_id": id}, options.FindOne().SetProjection(fields)).Decode(&task); err != nil {
		return err
	}
	key := evidenceKey(&task)
	if key == "" || task.DispatchGeneration != generation || task.Id != id {
		return errors.New("task completion no longer matches report evidence")
	}
	e := TaskReportEvidence{Key: key, Name: task.Name, Target: task.Target, Status: task.Status,
		CreatedAt: task.CreateTime, EndedAt: *task.EndTime}
	assets := evidenceWindow(&task, "taskId", "update_time", "last_status_change_time", "create_time")
	if err := evidenceRows(ctx, db, "asset", bson.M{"$and": bson.A{assets, AssetAssessmentEvidenceFilter()}},
		reportAssetFields(), &e.Assets); err != nil {
		return err
	}
	if err := evidenceRows(ctx, db, "vul", evidenceWindow(&task, "task_id", "last_seen_time", "create_time"),
		bson.M{"authority": 1, "url": 1, "pocfile": 1, "severity": 1, "result": 1, "create_time": 1}, &e.Vuls); err != nil {
		return err
	}
	if err := e.captureDirectories(ctx, db, &task); err != nil {
		return err
	}
	e.reconcile(&task)
	var current MainTask
	if err := tasks.FindOne(ctx, bson.M{"_id": id}, options.FindOne().SetProjection(bson.M{
		"status": 1, "dispatch_generation": 1, "end_time": 1, "update_time": 1,
	})).Decode(&current); err != nil {
		return err
	}
	if evidenceKey(&current) != key || current.Status != task.Status || !current.UpdateTime.Equal(task.UpdateTime) {
		return errors.New("task changed during evidence capture")
	}
	// GridFS files._id and (files_id, n) are unique. Only a previously
	// committed, readable capture counts as success on duplicate delivery.
	meta := bson.M{
		"task_id": id, "end_time": e.EndedAt, "reconciled": e.Reconciled, "generation": generation,
		"assets": len(e.Assets), "vulnerabilities": len(e.Vuls), "directories": len(e.Dirs), "conclusion": e.Conclusion,
	}
	err = writeReportPayload(ctx, db, taskEvidenceBucket, key, taskID, meta, &e)
	if mongo.IsDuplicateKeyError(err) {
		if saved, readErr := ReadTaskReportEvidence(ctx, db, &task); readErr == nil && saved != nil {
			// Only the persisted rows can repair missing assessment references.
			return saved.finishCapture(ctx, db, &task)
		}
	}
	if err != nil {
		return err
	}
	return e.finishCapture(ctx, db, &task)
}

func (e *TaskReportEvidence) captureDirectories(ctx context.Context, db *mongo.Database, task *MainTask) error {
	window := evidenceWindow(task, "main_task_id", "create_time")
	pending := bson.M{"$elemMatch": window}
	// 同一条台账上的匹配观察按新到旧排列。旧记录仍使用原有任务和时间过滤。
	filter := bson.M{"$or": bson.A{
		bson.M{"report_pending": pending}, evidenceWindow(task, "main_task_id", "scan_time", "create_time"),
	}}
	fields := bson.M{"authority": 1, "url": 1, "path": 1, "status_code": 1, "content_length": 1, "content_type": 1, "title": 1, "create_time": 1, "report_pending": pending}
	var rows []struct {
		Current DirScanResult   `bson:",inline"`
		Pending []DirScanResult `bson:"report_pending"`
	}
	if err := evidenceRows(ctx, db, "dirscan_result", filter, fields, &rows); err != nil {
		return err
	}
	for _, row := range rows {
		dir := row.Current
		if len(row.Pending) > 0 {
			p := row.Pending[0]
			dir = DirScanResult{Id: dir.Id, Authority: p.Authority, URL: p.URL, Path: p.Path, StatusCode: p.StatusCode,
				ContentLength: p.ContentLength, ContentType: p.ContentType, Title: p.Title, CreateTime: p.CreateTime}
		}
		e.Dirs = append(e.Dirs, dir)
	}
	return nil
}

// 只有已提交的快照才能释放本次留证数据。不能清理重跑或其他任务的观察。
func (e *TaskReportEvidence) finishCapture(ctx context.Context, db *mongo.Database, task *MainTask) error {
	if err := e.linkAssessmentRows(ctx, db, task); err != nil {
		return err
	}
	// 同一窗口内也可能有未进入快照的迟到记录。按台账编号、观察时间和报告内容核对。
	window := evidenceWindow(task, "main_task_id", "create_time")
	const batchSize = 200
	for start := 0; start < len(e.Dirs); start += batchSize {
		batch := e.Dirs[start:min(start+batchSize, len(e.Dirs))]
		writes := make([]mongo.WriteModel, 0, len(batch))
		for i := range batch {
			dir := &batch[i]
			match := bson.M{"$and": bson.A{window, directoryReportFields(dir, dir.CreateTime)}}
			writes = append(writes, mongo.NewUpdateOneModel().SetFilter(bson.M{"_id": dir.Id}).
				SetUpdate(bson.M{"$pull": bson.M{"report_pending": match}}))
		}
		if _, err := db.Collection("dirscan_result").BulkWrite(ctx, writes); err != nil {
			return err
		}
	}
	return nil
}

// Link only asset IDs in the committed completion snapshot. Never stamp an
// import just because it names a task, or a row changed since capture.
// Missing links suspend scoring without invalidating the report itself.
func (e *TaskReportEvidence) linkAssessmentRows(ctx context.Context, db *mongo.Database, task *MainTask) error {
	if !e.Reconciled || e.Status != TaskStatusSuccess ||
		(e.Conclusion != VulnerabilityConclusionFindings && e.Conclusion != VulnerabilityConclusionNoFindings) {
		return nil
	}
	for offset := 0; offset < len(e.Assets); offset += 500 {
		batch := e.Assets[offset:min(offset+500, len(e.Assets))]
		ids := make([]primitive.ObjectID, 0, len(batch))
		for _, asset := range batch {
			if !asset.Id.IsZero() {
				ids = append(ids, asset.Id)
			}
		}
		filter := bson.M{"$and": bson.A{
			bson.M{"_id": bson.M{"$in": ids}},
			AssetAssessmentEvidenceFilter(),
			evidenceWindow(task, "taskId", "update_time", "last_status_change_time", "create_time"),
		}}
		ref := bson.M{"key": bson.M{"$literal": e.Key}, "observed_task": "$taskId"}
		update := mongo.Pipeline{{{Key: "$set", Value: bson.M{"assessment_ref": ref}}}}
		if _, err := db.Collection("asset").UpdateMany(ctx, filter, update); err != nil {
			return fmt.Errorf("link report assets: %w", err)
		}
	}
	return nil
}

func ReadTaskReportEvidence(ctx context.Context, db *mongo.Database, task *MainTask) (*TaskReportEvidence, error) {
	key := evidenceKey(task)
	if key == "" {
		return nil, nil
	}
	var e TaskReportEvidence
	err := readReportPayload(ctx, db, taskEvidenceBucket, key, &e)
	if errors.Is(err, gridfs.ErrFileNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if e.Key != key || e.Status != task.Status || !e.EndedAt.Equal(*task.EndTime) {
		return nil, errors.New("report evidence mismatch")
	}
	// 旧快照不改写。任务入口不得根据有冲突的成功摘要发布新的正式版本。
	if !consistentReportSummary(task, e.Conclusion) {
		e.Reconciled = false
		e.Conclusion = VulnerabilityConclusionNotEvaluated
	}
	return &e, nil
}

func consistentReportSummary(task *MainTask, conclusion string) bool {
	s := task.ScanSummary
	return task.Status != TaskStatusSuccess || (consistentSuccess(s) &&
		(conclusion != VulnerabilityConclusionNoFindings || (HasRiskAssessmentEvidence(s) &&
			s.VulnerabilityConclusion == conclusion && s.Vulnerabilities == 0)))
}
