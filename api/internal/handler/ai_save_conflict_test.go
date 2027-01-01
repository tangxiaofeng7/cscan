package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"

	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredAISaveConflictMongo(t *testing.T) {
	const secret = "private-storage-fixture"
	const path = "/api/v1/ai/config/save"
	changes := bson.M{
		"key":           "openai|https://changed.invalid|other",
		"sealed_secret": []byte("concurrent-rotation"),
		"secret":        "unexpected-legacy-value",
		"update_time":   time.Unix(1700000000, 0),
	}
	for field, value := range changes {
		t.Run(field, func(t *testing.T) {
			a := newManagementAPI(t)
			_, admin := a.account(t, "ai-editor", model.RoleSuperadmin)
			a.s.Config.AIConfigKey = "storage-fixture"
			ctx := t.Context()
			coll := a.s.MongoDB.Collection("api_config")
			filter := bson.M{"platform": "ai"}
			form := types.AIConfigSaveReq{
				Protocol: "openai", BaseUrl: "https://settings.invalid", Model: "before", ApiKey: secret,
			}
			var created types.APIConfigSaveResp
			a.check(t, admin, http.MethodPost, path, form, 200, 0, &created)
			row, err := coll.FindOne(ctx, filter).Raw()
			require.NoError(t, err)
			form.Id, form.Revision = row.Lookup("_id").ObjectID().Hex(), created.Revision
			form.Model, form.ApiKey = "stale", ""

			// 旧版写入者可能只修改单个字段。让该更新发生在配置读取后、实际保存前。
			var once sync.Once
			var latest bson.Raw
			var changeErr error
			var plaintext bool
			monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
				if e.CommandName == "update" && e.Command.Lookup("update").StringValue() == coll.Name() {
					once.Do(func() {
						plaintext = bytes.Contains(e.Command, []byte(secret))
						latest, changeErr = coll.FindOneAndUpdate(ctx, filter, bson.M{"$set": bson.M{field: value}},
							options.FindOneAndUpdate().SetReturnDocument(options.After)).Raw()
					})
				}
			}}
			client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
			require.NoError(t, err)
			original := a.s.MongoDB
			t.Cleanup(func() {
				a.s.MongoDB = original
				closeFixtureClient(t, client)
			})
			a.s.MongoDB = client.Database(original.Name())
			var raw json.RawMessage
			a.check(t, admin, http.MethodPost, path, form, 200, 409, &raw)
			require.NoError(t, changeErr)
			require.NotEmpty(t, latest)
			require.False(t, plaintext)
			require.False(t, bytes.Contains(raw, []byte(secret)))
			saved, err := coll.FindOne(ctx, filter).Raw()
			require.NoError(t, err)
			require.True(t, bytes.Equal(latest, saved))
			t.Logf("POST %s http=200 business=409", path)
		})
	}
}
