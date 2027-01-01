package logic

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// 仅允许持久化的结束状态。暂停仍可恢复，进度百分比也不能证明已结束。
var archivableTaskStatuses = []string{
	model.TaskStatusSuccess, model.TaskStatusLegacyCompleted, model.TaskStatusPartial,
	model.TaskStatusFailure, model.TaskStatusStopped, model.TaskStatusRevoked,
}

func canArchiveTask(task *model.MainTask) bool {
	return !task.Archived && slices.Contains(archivableTaskStatuses, task.Status)
}

const archiveHistoryLimit = 50

// Allow legacy records with no journal. Otherwise the counter and bounded
// history must be consistent before either the batch check or the write.
func archiveJournalWritable() bson.M {
	const count, history = "$archive_change_count", "$archive_changes"
	countType := bson.M{"$type": count}
	size := bson.M{"$cond": bson.A{bson.M{"$isArray": history}, bson.M{"$size": history}, -1}}
	return bson.M{"$or": bson.A{
		bson.M{"$and": bson.A{
			bson.M{"$eq": bson.A{countType, "missing"}},
			bson.M{"$eq": bson.A{bson.M{"$type": history}, "missing"}},
		}},
		bson.M{"$and": bson.A{
			bson.M{"$in": bson.A{countType, bson.A{"int", "long"}}},
			bson.M{"$gte": bson.A{count, 0}},
			bson.M{"$lt": bson.A{count, int64(math.MaxInt64)}},
			bson.M{"$eq": bson.A{size, bson.M{"$min": bson.A{count, archiveHistoryLimit}}}},
		}},
	}}
}

// 原始 BSON 中的操作者和批次号只留在数据库。独立解析可避免旧记录或异常审计数据影响详情。
func taskArchiveHistory(task *model.MainTask) *types.TaskArchiveHistory {
	h := &types.TaskArchiveHistory{Events: []types.TaskArchiveEvent{}}
	if task.ArchiveChangeCount.IsZero() && task.ArchiveChanges.IsZero() {
		return h
	}
	// 字段残缺、事件断链时不输出无法核实的明细，也不从最后一次操作者推造旧事件。
	h.Truncated = true
	count, ok := task.ArchiveChangeCount.Int64OK()
	if n, small := task.ArchiveChangeCount.Int32OK(); small {
		count, ok = int64(n), true
	}
	if !ok || count < 0 {
		return h
	}
	h.RecordedCount = count
	raw, ok := task.ArchiveChanges.ArrayOK()
	if !ok {
		return h
	}
	entries, err := raw.Values()
	if err != nil || int64(len(entries)) != min(count, archiveHistoryLimit) {
		return h
	}
	events := make([]types.TaskArchiveEvent, 0, len(entries))
	seen := make(map[primitive.ObjectID]bool, len(entries))
	expected := task.Archived
	for i := len(entries) - 1; i >= 0; i-- {
		doc, valid := entries[i].DocumentOK()
		if !valid {
			return h
		}
		id, hasID := doc.Lookup("operation_id").ObjectIDOK()
		actor, hasActor := doc.Lookup("actor_id").StringValueOK()
		at, hasTime := doc.Lookup("at").TimeOK()
		from, hasFrom := doc.Lookup("from_archived").BooleanOK()
		to, hasTo := doc.Lookup("to_archived").BooleanOK()
		if !hasID || id.IsZero() || seen[id] || !hasActor || strings.TrimSpace(actor) == "" ||
			!hasTime || at.IsZero() || at.Year() < 1 || at.Year() > 9999 ||
			!hasFrom || !hasTo || from == to || to != expected {
			return h
		}
		seen[id] = true
		expected = from
		events = append(events, types.TaskArchiveEvent{
			At: at.UTC().Format(time.RFC3339Nano), FromArchived: from, ToArchived: to,
		})
	}
	h.Events = events
	h.Truncated = count > archiveHistoryLimit
	return h
}

// SetTaskArchive 只改变任务的可见性并留存变更记录，不改变执行状态、更新时间或台账。
func SetTaskArchive(ctx context.Context, store *svc.ServiceContext, ids []string, archive bool) *types.BaseResp {
	if len(ids) == 0 {
		return &types.BaseResp{Code: 400, Msg: "请选择任务"}
	}
	oids := make([]primitive.ObjectID, 0, len(ids))
	seen := make(map[primitive.ObjectID]bool, len(ids))
	for _, id := range ids {
		oid, err := primitive.ObjectIDFromHex(id)
		if err != nil || oid.IsZero() || seen[oid] {
			return &types.BaseResp{Code: 400, Msg: "任务 ID 无效或重复"}
		}
		seen[oid] = true
		oids = append(oids, oid)
	}
	actor, _ := ctx.Value(middleware.UserIdKey).(string)
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return &types.BaseResp{Code: 401, Msg: "无法确认操作者，请重新登录"}
	}

	action := "恢复"
	// 归档与恢复均要求明确的结束状态，已归档但状态缺失或未知的记录保持只读。
	filter := bson.M{
		"_id":      bson.M{"$in": oids},
		"status":   bson.M{"$in": archivableTaskStatuses},
		"archived": true,
	}
	archiveTypes := bson.A{"bool"}
	if archive {
		action = "归档"
		filter["archived"] = bson.M{"$ne": true}
		archiveTypes = append(archiveTypes, "missing")
	}
	// 普通相等和 $in 查询也会匹配数组中的元素。校验字段本身类型，旧记录仅允许缺少归档标记。
	filter["$expr"] = bson.M{"$and": bson.A{
		bson.M{"$eq": bson.A{bson.M{"$type": "$status"}, "string"}},
		bson.M{"$in": bson.A{bson.M{"$type": "$archived"}, archiveTypes}},
		archiveJournalWritable(),
	}}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tasks := store.GetMainTaskModel()
	conflict := &types.BaseResp{Code: 409, Msg: "任务不存在、状态已变化或归档记录异常，请刷新核对。仅明确已结束的任务可归档或恢复"}
	// 批量操作先整批校验，写入仍附带原条件，以免并发修改后覆盖新状态。
	if len(ids) > 1 {
		count, err := tasks.Count(ctx, filter)
		if err != nil {
			logx.WithContext(ctx).Errorf("check task archive state: %T", err)
			return &types.BaseResp{Code: 500, Msg: "无法核对任务状态，本次未作更改"}
		}
		if count != int64(len(ids)) {
			return conflict
		}
	}
	// 同一批次共用关联标识。只有实际匹配的文档才会同时改变可见性、递增计数并追加事件。
	at := time.Now().UTC()
	event := bson.M{
		"operation_id": primitive.NewObjectID(), "at": at, "actor_id": actor,
		"from_archived": !archive, "to_archived": archive,
	}
	result, err := tasks.Collection().UpdateMany(ctx, filter, bson.M{
		"$set":  bson.M{"archived": archive, "archive_changed_at": at, "archive_changed_by": actor},
		"$inc":  bson.M{"archive_change_count": int64(1)},
		"$push": bson.M{"archive_changes": bson.M{"$each": bson.A{event}, "$slice": -archiveHistoryLimit}},
	})
	// 批量写入中断时也可能已有部分变更。
	InvalidateDashboardSummary(store)
	if err != nil {
		logx.WithContext(ctx).Errorf("set task archive state: %T", err)
		return &types.BaseResp{Code: 500, Msg: action + "结果未确认，请刷新核对任务列表和归档列表"}
	}
	if result.MatchedCount == 0 {
		return conflict
	}
	if result.ModifiedCount != int64(len(ids)) {
		return &types.BaseResp{Code: 409, Msg: fmt.Sprintf("仅确认%s %d/%d 条任务，请刷新核对剩余记录", action, result.ModifiedCount, len(ids))}
	}
	return &types.BaseResp{Code: 0, Msg: fmt.Sprintf("已%s %d 条任务", action, result.ModifiedCount)}
}
