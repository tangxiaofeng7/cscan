package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// CronRecordSnapshot 同一次读取的详情和写入前提。revision 只用于比较，不授予权限。
type CronRecordSnapshot struct {
	Record   CronTask
	stored   bson.D
	revision string
}

func (s *CronRecordSnapshot) EditRevision() string {
	if s == nil {
		return ""
	}
	return s.revision
}

// 这些值会独立刷新，不参与用户编辑版本的比较。
var cronDisplayFields = []string{"run_count", "last_run_time", "next_run_time"}

func (m *CronTaskModel) FindRecordForEdit(ctx context.Context, id string) (*CronRecordSnapshot, error) {
	raw, err := m.coll.FindOne(ctx, bson.M{"cron_task_id": id}).Raw()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s CronRecordSnapshot
	if err := bson.Unmarshal(raw, &s.Record); err != nil {
		return nil, err
	}
	isSpacePlan := s.Record.TaskType == string(CronTaskTypeSpaceEngine) && !s.Record.Id.IsZero() &&
		(s.Record.Status == "enable" || s.Record.Status == "disable")
	if s.Record.CronTaskId != id || s.Record.ManagementRestricted() || (!isSpacePlan && s.Record.NameRevision() == "") {
		return &s, nil
	}
	// 直接比较存量 BSON，保留旧字段、空值与数组顺序。无需解析或重新序列化配置内容。
	fields, err := raw.Elements()
	if err != nil {
		return nil, err
	}
	hash := sha256.New()
	for _, field := range fields {
		key := field.Key()
		if slices.Contains(cronDisplayFields, key) {
			continue
		}
		s.stored = append(s.stored, bson.E{Key: key, Value: field.Value()})
		hash.Write(field)
	}
	s.revision = hex.EncodeToString(hash.Sum(nil))
	return &s, nil
}

func nextRecordTime(previous time.Time) time.Time {
	now := time.Now().UTC().Truncate(time.Millisecond)
	if !now.After(previous) {
		return previous.Add(time.Millisecond)
	}
	return now
}

// UpdateRecordIfCurrent 只允许更新读到的同一条、同一类型的记录。调用方必须先复核编辑权限。
func (m *CronTaskModel) UpdateRecordIfCurrent(ctx context.Context, old *CronRecordSnapshot, revision string, update bson.M) (bool, error) {
	if old == nil || old.Record.Id.IsZero() || old.Record.CronTaskId == "" || update["task_type"] != old.Record.TaskType {
		return false, nil
	}
	filter := bson.M{"_id": old.Record.Id, "cron_task_id": old.Record.CronTaskId, "task_type": old.Record.TaskType}
	switch CronTaskType(old.Record.TaskType) {
	case CronTaskTypeScan, CronTaskTypeSpaceEngine:
		if revision == "" || revision != old.revision || len(old.stored) == 0 {
			return false, nil
		}
		// 读取后仍可能有人写入。将相同的字段比较放进单条更新条件，旧值只能作为字面量。
		fields := bson.M{"$filter": bson.M{
			"input": bson.M{"$objectToArray": "$$ROOT"},
			"cond":  bson.M{"$not": bson.A{bson.M{"$in": bson.A{"$$this.k", cronDisplayFields}}}},
		}}
		filter["$expr"] = bson.M{"$eq": bson.A{bson.M{"$arrayToObject": fields}, bson.M{"$literal": old.stored}}}
	default:
		return false, nil
	}
	set := make(bson.M, len(update)+1)
	for key, value := range update {
		switch key {
		case "_id", "cron_task_id", "status", "create_time", "update_time":
			return false, nil
		}
		set[key] = value
	}
	set["update_time"] = nextRecordTime(old.Record.UpdateTime)
	result, err := m.coll.UpdateOne(ctx, filter, bson.M{"$set": set},
		options.Update().SetCollation(&options.Collation{Locale: "simple"}))
	if err != nil {
		return false, err
	}
	return result.MatchedCount == 1 && result.ModifiedCount == 1, nil
}
