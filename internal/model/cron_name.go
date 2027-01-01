package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// NameRevision 绑定已读记录的身份和管理字段。仅用于比较版本，不能替代权限检查。
func (c *CronTask) NameRevision() string {
	if c == nil || c.Id.IsZero() || c.CronTaskId == "" || strings.TrimSpace(c.Name) == "" || c.TaskType != string(CronTaskTypeScan) ||
		(c.Status != "enable" && c.Status != "disable") || PrivateSetting(c.Name) {
		return ""
	}
	raw, _ := json.Marshal([]string{c.Id.Hex(), c.CronTaskId, c.Name, c.TaskType, c.Status,
		c.UpdateTime.UTC().Format(time.RFC3339Nano)})
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

// RenameRecord 只读写管理元数据。没有匹配的记录或版本已经变化时不创建、不覆盖。
func (m *CronTaskModel) RenameRecord(ctx context.Context, id, revision, newName string) (bool, error) {
	name := strings.TrimSpace(newName)
	if id == "" || name == "" || revision == "" || PrivateSetting(name) {
		return false, nil
	}
	projection := bson.M{"_id": 1, "cron_task_id": 1, "name": 1, "task_type": 1, "status": 1, "update_time": 1}
	var old CronTask
	err := m.coll.FindOne(ctx, bson.M{"cron_task_id": id}, options.FindOne().SetProjection(projection)).Decode(&old)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if old.CronTaskId != id || old.NameRevision() != revision || old.Name == name {
		return false, nil
	}
	filter := bson.M{"_id": old.Id, "cron_task_id": id, "task_type": old.TaskType,
		"name": old.Name, "status": old.Status, "update_time": old.UpdateTime}
	timeTypes := bson.A{"date"}
	if old.UpdateTime.IsZero() {
		// 兼容缺失或为空的历史时间，不得匹配后来新增的有效时间。
		filter["update_time"] = bson.M{"$in": bson.A{nil, time.Time{}}}
		timeTypes = append(timeTypes, "missing", "null")
	}
	// MongoDB 的等值查询也能命中数组元素。原值核对必须要求字段本身是标量。
	types := bson.A{bson.M{"$in": bson.A{bson.M{"$type": "$update_time"}, timeTypes}}}
	for _, field := range []string{"cron_task_id", "name", "task_type", "status"} {
		types = append(types, bson.M{"$eq": bson.A{bson.M{"$type": "$" + field}, "string"}})
	}
	filter["$expr"] = bson.M{"$and": types}
	// BSON 时间精确到毫秒，快速改回原名也不能让旧修订号重新生效。
	now := nextRecordTime(old.UpdateTime)
	result, err := m.coll.UpdateOne(ctx, filter, bson.M{"$set": bson.M{"name": name, "update_time": now}})
	if err != nil {
		return false, err
	}
	return result.MatchedCount == 1 && result.ModifiedCount == 1, nil
}
