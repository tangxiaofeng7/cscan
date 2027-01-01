package model

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// CronDeleteRecord 仅保留授权和写入核对需要的字段，不把计划配置带入删除条件。
type CronDeleteRecord struct {
	Id         primitive.ObjectID `bson:"_id" json:"-"`
	CronTaskId string             `bson:"cron_task_id" json:"-"`
	TaskType   string             `bson:"task_type" json:"-"`
	Status     string             `bson:"status" json:"-"`
	UpdateTime *time.Time         `bson:"update_time" json:"-"`
}

func (m *CronTaskModel) FindForDeletion(ctx context.Context, ids []string) (map[string]CronDeleteRecord, error) {
	projection := bson.M{"cron_task_id": 1, "task_type": 1, "status": 1, "update_time": 1}
	opts := options.Find().SetProjection(projection).SetCollation(&options.Collation{Locale: "simple"})
	cur, err := m.coll.Find(ctx, bson.M{"cron_task_id": bson.M{"$in": ids}}, opts)
	if err != nil {
		return nil, err
	}
	var rows []CronDeleteRecord
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	selected := make(map[string]CronDeleteRecord, len(rows))
	for _, row := range rows {
		if _, duplicate := selected[row.CronTaskId]; duplicate || row.CronTaskId == "" || row.Id.IsZero() {
			return nil, errors.New("ambiguous plan selection")
		}
		selected[row.CronTaskId] = row
	}
	return selected, nil
}

// DeleteRecordIfCurrent 不允许同业务编号的替换记录或已变更的计划被旧请求删除。
func (m *CronTaskModel) DeleteRecordIfCurrent(ctx context.Context, row CronDeleteRecord) (bool, error) {
	if row.Id.IsZero() || row.CronTaskId == "" || (row.Status != StatusEnable && row.Status != StatusDisable) {
		return false, nil
	}
	// 普通字段相等查询也能匹配含该值的数组。逐项比较原始标量，兼容未写时间的旧记录。
	current := bson.A{"$cron_task_id", "$task_type", "$status", bson.M{"$ifNull": bson.A{"$update_time", nil}}}
	previous := bson.A{row.CronTaskId, row.TaskType, row.Status, row.UpdateTime}
	filter := bson.M{"_id": row.Id, "$expr": bson.M{"$eq": bson.A{current, bson.M{"$literal": previous}}}}
	result, err := m.coll.DeleteOne(ctx, filter, options.Delete().SetCollation(&options.Collation{Locale: "simple"}))
	if err != nil {
		return false, err
	}
	return result.DeletedCount == 1, nil
}
