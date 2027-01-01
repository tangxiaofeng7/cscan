package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"cscan/api/internal/handler/task"
	"cscan/api/internal/middleware"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/internal/scheduler"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// There is no scheduler loop, worker, network target or enabled module.
func TestCronOwnershipMongo(t *testing.T) {
	s := importFixture(t)
	db := s.MongoDB
	local := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: local.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	s.RedisClient = client
	s.Scheduler = scheduler.NewScheduler(client)
	s.UserModel, s.RoleModel = model.NewUserModel(db), model.NewRoleModel(db)
	s.CronTaskModel = model.NewCronTaskModel(db)
	uid, org := primitive.NewObjectID(), primitive.NewObjectID()
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, uid.Hex())
	const host = "192.0.2.17"
	const targetID = "ip:" + host
	insert := func(coll string, data bson.M) {
		t.Helper()
		_, err := db.Collection(coll).InsertOne(ctx, data)
		require.NoError(t, err)
	}
	insert(model.UserCollection, bson.M{"_id": uid, "role": "editor", "status": model.StatusEnable})
	insert(model.RoleCollection, bson.M{"name": "editor", "menu_paths": bson.A{"/cron-task/edit/:id"}})
	insert("organization", bson.M{"_id": org, "name": "local", "status": model.StatusEnable})
	insert("asset", bson.M{"host": host, "authority": host, "source": "import", "org_id": org.Hex()})
	insert("asset_target_meta", bson.M{"_id": targetID, "target_type": "ip", "target_value": host})
	insert("cron_task", bson.M{"cron_task_id": "record", "name": "local", "task_type": "scan", "status": "disable"})
	save := func(spec string) {
		t.Helper()
		record, err := s.CronTaskModel.FindRecordForEdit(ctx, "record")
		require.NoError(t, err)
		body, err := json.Marshal(map[string]any{
			"id": "record", "name": "local", "editRevision": record.EditRevision(), "taskType": "scan",
			"targetMode": "asset", "orgId": org.Hex(), "assetIds": []string{targetID},
			"scheduleType": "cron", "cronSpec": spec, "configSource": "custom", "config": "{}",
		})
		require.NoError(t, err)
		r := httptest.NewRequestWithContext(ctx, "POST", "/api/v1/task/cron/update", bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		task.CronTaskUpdateHandler(s)(w, r)
		var result types.BaseResp
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Zero(t, result.Code, result.Msg)
	}
	save("0 0 1 * * *")
	record, err := s.CronTaskModel.FindByCronTaskId(ctx, "record")
	require.NoError(t, err)
	require.Equal(t, "disable", record.Status)
	require.Equal(t, org.Hex(), record.OrgId)
	message := func(owner string, ids []string) *CronExecuteMessage {
		t.Helper()
		body, err := json.Marshal(map[string]any{
			"cronTaskId": record.CronTaskId, "taskName": record.Name, "orgId": owner,
			"targetMode": record.TargetMode, "assetIds": ids, "target": record.Target, "config": record.Config,
		})
		require.NoError(t, err)
		var msg CronExecuteMessage
		require.NoError(t, json.Unmarshal(body, &msg))
		return &msg
	}
	scoped := message(record.OrgId, record.AssetIds)
	scoped.Config = `{"orgId":"legacy","target":"stale.invalid","extra":9007199254740993,"batchSize":1}`
	require.NoError(t, createAndPushCronTask(ctx, s, s.Scheduler, scoped))
	var parent model.MainTask
	require.NoError(t, db.Collection("maintask").FindOne(ctx, bson.M{"cron_rule": "record"}).Decode(&parent))
	batches, err := s.GetExecutorTaskModel().FindByMainTaskId(ctx, parent.Id.Hex(), 1, 10)
	require.NoError(t, err)
	require.Len(t, batches, 1)
	var batch struct {
		OrgID string `json:"orgId"`
	}
	require.NoError(t, json.Unmarshal([]byte(batches[0].Config), &batch))
	t.Run("ownership", func(t *testing.T) {
		require.Equal(t, org.Hex(), parent.OrgId)
		var settings map[string]any
		require.NoError(t, json.Unmarshal([]byte(parent.Config), &settings))
		require.Equal(t, org.Hex(), settings["orgId"])
		require.Equal(t, org.Hex(), batch.OrgID)
		require.Equal(t, host, parent.Target)
		require.Equal(t, host, settings["target"])
		require.Contains(t, parent.Config, "9007199254740993")
		require.Contains(t, batches[0].Config, "9007199254740993")
	})
	_, err = model.NewAssetWriteService(db).SaveAssets(ctx, parent.Id.Hex(), batch.OrgID, []*model.ScannerAsset{
		{Host: host, Port: 80, Authority: host + ":80"},
	})
	require.NoError(t, err)
	t.Run("still listed", func(t *testing.T) {
		owners, err := s.GetAssetTargetMetaModel().VerifiedTargetOwners(ctx, org.Hex())
		require.NoError(t, err)
		require.True(t, owners[targetID])
		row, err := s.GetAssetModel().FindByHostPort(ctx, host, 80)
		require.NoError(t, err)
		require.Equal(t, org.Hex(), row.OrgId)
	})
	save("0 0 2 * * *")
	unverified := message("", record.AssetIds)
	unverified.Config = `{"orgId":"legacy"}`
	empty := message(org.Hex(), record.AssetIds)
	empty.Config = "null"
	fractional := message(org.Hex(), record.AssetIds)
	fractional.Config = `{"batchSize":1.5}`
	for _, bad := range []*CronExecuteMessage{
		empty, unverified, fractional,
		message(primitive.NewObjectID().Hex(), record.AssetIds),
		message(org.Hex(), nil), message(org.Hex(), []string{"ip:192.0.2.18"}),
	} {
		require.Error(t, createAndPushCronTask(ctx, s, s.Scheduler, bad))
	}
	_, err = db.Collection("asset_target_meta").UpdateByID(ctx, targetID, bson.M{"$set": bson.M{"archived": true}})
	require.NoError(t, err)
	require.Error(t, createAndPushCronTask(ctx, s, s.Scheduler, message(record.OrgId, record.AssetIds)))
	count, err := db.Collection("maintask").CountDocuments(ctx, bson.M{})
	require.NoError(t, err)
	require.Equal(t, int64(1), count)
}
