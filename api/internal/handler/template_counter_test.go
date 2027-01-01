package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredTemplateCounterMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "template-counter", model.RoleSuperadmin)
	coll := a.s.MongoDB.Collection("scan_template")
	const path = "/api/v1/task/template/use"
	for _, change := range []string{"none", "restricted", "removed"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			id := primitive.NewObjectID()
			selector := bson.M{"_id": id}
			// 使用空对象核对管理端回执和计数，不创建任何任务。
			_, err := coll.InsertOne(ctx, bson.M{"_id": id, "name": "counter-note", "is_builtin": true, "config": "{}", "use_count": 4})
			require.NoError(t, err)
			var once sync.Once
			var latest bson.Raw
			var editErr error
			monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
				if e.CommandName != "update" || e.Command.Lookup("update").StringValue() != coll.Name() {
					return
				}
				once.Do(func() {
					switch change {
					case "restricted":
						latest, editErr = coll.FindOneAndUpdate(ctx, selector, bson.M{"$set": bson.M{
							"description": "token=private-counter-note",
						}}, options.FindOneAndUpdate().SetReturnDocument(options.After)).Raw()
					case "removed":
						_, editErr = coll.DeleteOne(ctx, selector)
					}
				})
			}}
			client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
			require.NoError(t, err)
			t.Cleanup(func() { closeFixtureClient(t, client) })
			a.s.ScanTemplateModel = model.NewScanTemplateModel(client.Database(a.s.MongoDB.Name()))
			code := 409
			if change == "none" {
				code = 0
			}
			var raw json.RawMessage
			a.check(t, admin, http.MethodPost, path, bson.M{"id": id.Hex()}, 200, code, &raw)
			require.NoError(t, editErr)
			require.False(t, bytes.Contains(raw, []byte("private-counter-note")))
			var reply types.ScanTemplateDetailResp
			require.NoError(t, json.Unmarshal(raw, &reply))
			if change == "none" {
				require.NotNil(t, reply.Data)
				require.Equal(t, id.Hex(), reply.Data.Id)
				require.Equal(t, 5, reply.Data.UseCount)
				var stored model.ScanTemplate
				require.NoError(t, coll.FindOne(ctx, selector).Decode(&stored))
				require.Equal(t, 5, stored.UseCount)
			} else {
				require.Nil(t, reply.Data)
				after, err := coll.FindOne(ctx, selector).Raw()
				if change == "restricted" {
					require.NoError(t, err)
					require.True(t, bytes.Equal(latest, after))
				} else {
					require.ErrorIs(t, err, mongo.ErrNoDocuments)
				}
			}
			t.Logf("POST %s http=200 business=%d", path, code)
		})
	}
}
