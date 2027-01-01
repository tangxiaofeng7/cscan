package task

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"testing"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Reuse the exact web fixtures. Only drafts and a disabled schedule are stored.
func TestStoredPortSettingsMongo(t *testing.T) {
	ctx, db, _ := openPlanRecordsMongo(t)
	uid := primitive.NewObjectID()
	ctx = context.WithValue(ctx, middleware.UserIdKey, uid.Hex())
	_, err := db.Collection(model.UserCollection).InsertOne(ctx, bson.M{
		"_id": uid, "role": "editor", "status": model.StatusEnable,
	})
	require.NoError(t, err)
	_, err = db.Collection(model.RoleCollection).InsertOne(ctx, bson.M{
		"name": "editor", "menu_paths": bson.A{"/cron-task/edit/:id"},
	})
	require.NoError(t, err)
	local := miniredis.RunT(t)
	cache := redis.NewClient(&redis.Options{Addr: local.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = cache.Close() })
	s := &svc.ServiceContext{
		MongoDB: db, RedisClient: cache, UserModel: model.NewUserModel(db),
		RoleModel: model.NewRoleModel(db), CronTaskModel: model.NewCronTaskModel(db),
	}
	decodePorts := func(config string) json.RawMessage {
		t.Helper()
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal([]byte(config), &fields))
		require.NotEmpty(t, fields["portscan"])
		return fields["portscan"]
	}
	standard, err := os.ReadFile("../../../../rules/scan-template/standard-scan.json")
	require.NoError(t, err)
	custom, err := os.ReadFile("../../../../web/src/tests/fixtures/storedPortSettings.json")
	require.NoError(t, err)
	for name, ports := range map[string]json.RawMessage{"standard": decodePorts(string(standard)), "custom": custom} {
		config, err := json.Marshal(map[string]json.RawMessage{"portscan": ports})
		require.NoError(t, err)
		req := httptest.NewRequestWithContext(ctx, "POST", "/", nil)
		prefs := logic.NewScanConfigLogic(ctx, s)
		saved, err := prefs.SaveScanConfig(req, &types.SaveScanConfigReq{Config: string(config)})
		require.NoError(t, err)
		require.Zero(t, saved.Code)
		read, err := prefs.GetScanConfig(req)
		require.NoError(t, err)
		require.Zero(t, read.Code)
		require.JSONEq(t, string(ports), string(decodePorts(read.Config)))

		draft, err := logic.NewMainTaskCreateLogic(ctx, s).MainTaskCreate(&types.MainTaskCreateReq{
			SaveAsDraft: true, Name: name, Target: "sample.invalid", Config: read.Config,
		})
		require.NoError(t, err)
		require.Zero(t, draft.Code, draft.Msg)
		record, err := s.GetMainTaskModel().FindById(ctx, draft.Id)
		require.NoError(t, err)
		require.Equal(t, model.TaskStatusCreated, record.Status)
		require.JSONEq(t, string(ports), string(decodePorts(record.Config)))

		_, err = db.Collection("cron_task").InsertOne(ctx, bson.M{
			"cron_task_id": name, "name": name, "task_type": "scan", "status": "disable",
			"config": string(config), "config_source": "custom", "target": "sample.invalid",
			"target_mode": "manual", "schedule_type": "cron", "cron_spec": "0 0 1 * * *",
		})
		require.NoError(t, err)
		original, err := s.CronTaskModel.FindRecordForEdit(ctx, name)
		require.NoError(t, err)
		data, err := json.Marshal(CronTaskSaveReq{
			Id: name, Name: name, TaskType: "scan", ScheduleType: "cron", CronSpec: "0 0 2 * * *",
			EditRevision: original.EditRevision(), Target: "sample.invalid", TargetMode: "manual",
			ConfigSource: "custom", Config: read.Config,
		})
		require.NoError(t, err)
		r := httptest.NewRequestWithContext(ctx, "POST", cronUpdatePath, bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		CronTaskUpdateHandler(s)(w, r)
		require.Equal(t, 200, w.Code)
		var response types.BaseResp
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		require.Zero(t, response.Code, response.Msg)
		plan, err := s.CronTaskModel.FindByCronTaskId(ctx, name)
		require.NoError(t, err)
		require.Equal(t, "disable", plan.Status)
		require.Equal(t, "0 0 2 * * *", plan.CronSpec)
		require.JSONEq(t, string(ports), string(decodePorts(plan.Config)))
	}
}
