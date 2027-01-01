package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"

	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredCronDeleteConflictMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "cron-delete-owner", model.RoleSuperadmin)
	// Exercise the registered admin routes without publishing removal events.
	cache := a.s.RedisClient
	a.s.RedisClient = nil
	t.Cleanup(func() { a.s.RedisClient = cache })
	coll := a.s.MongoDB.Collection("cron_task")
	const marker = "private-cron-delete-note"
	const at = primitive.DateTime(1700000000000)
	note := func(id primitive.ObjectID, key string) bson.D {
		return bson.D{
			{Key: "_id", Value: id}, {Key: "cron_task_id", Value: key},
			{Key: "name", Value: "Archived note"}, {Key: "status", Value: model.StatusDisable},
			{Key: "task_type", Value: "scan"}, {Key: "update_time", Value: at},
			{Key: "config", Value: `{"display":"` + marker + `"}`},
		}
	}
	for _, action := range []string{"delete", "batchDelete"} {
		for _, change := range []string{"replacement", "type", "timestamp", "status", "type array", "status array", "timestamp array"} {
			t.Run(action+"/"+change, func(t *testing.T) {
				ctx := t.Context()
				id := primitive.NewObjectID()
				key := "disabled-" + id.Hex()
				second, keep := key+"-second", key+"-keep"
				_, err := coll.InsertMany(ctx, []any{
					note(id, key), note(primitive.NewObjectID(), second), note(primitive.NewObjectID(), keep),
				})
				require.NoError(t, err)
				read := func(key string) bson.Raw {
					t.Helper()
					doc, err := coll.FindOne(ctx, bson.M{"cron_task_id": key}).Raw()
					require.NoError(t, err)
					return doc
				}
				unselected, other := read(keep), read(second)

				// A second connection changes one field immediately before the
				// selected document is deleted. A replacement reuses the business
				// ID and all metadata, including the original timestamp.
				var once sync.Once
				var exposed atomic.Bool
				var latest bson.Raw
				var editErr error
				monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
					if bytes.Contains(e.Command, []byte(marker)) {
						exposed.Store(true)
					}
					if e.CommandName != "delete" || e.Command.Lookup("delete").StringValue() != coll.Name() ||
						(!bytes.Contains(e.Command, append([]byte(key), 0)) && !bytes.Contains(e.Command, id[:])) {
						return
					}
					once.Do(func() {
						selector := bson.M{"_id": id}
						var update bson.M
						switch change {
						case "replacement":
							if _, editErr = coll.DeleteOne(ctx, selector); editErr != nil {
								return
							}
							next := primitive.NewObjectID()
							if _, editErr = coll.InsertOne(ctx, note(next, key)); editErr != nil {
								return
							}
							latest, editErr = coll.FindOne(ctx, bson.M{"_id": next}).Raw()
							return
						case "type":
							update = bson.M{"task_type": "space_engine"}
						case "timestamp":
							update = bson.M{"update_time": at + 1}
						case "status":
							update = bson.M{"status": "invalid"}
						case "type array":
							update = bson.M{"task_type": bson.A{"scan", "space_engine"}}
						case "status array":
							update = bson.M{"status": bson.A{model.StatusDisable}}
						case "timestamp array":
							update = bson.M{"update_time": bson.A{at}}
						}
						latest, editErr = coll.FindOneAndUpdate(ctx, selector, bson.M{"$set": update},
							options.FindOneAndUpdate().SetReturnDocument(options.After)).Raw()
					})
				}}
				client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
				require.NoError(t, err)
				t.Cleanup(func() { closeFixtureClient(t, client) })
				a.s.CronTaskModel = model.NewCronTaskModel(client.Database(a.s.MongoDB.Name()))
				path := "/api/v1/task/cron/" + action
				body := bson.M{"id": key}
				want := map[string]int{"requested": 1, "deleted": 0, "missing": 0, "failed": 1}
				if action == "batchDelete" {
					body = bson.M{"ids": []string{key, second}}
					want["requested"], want["deleted"] = 2, 1
				}
				var raw json.RawMessage
				a.check(t, admin, http.MethodPost, path, body, 200, 409, &raw)
				require.NoError(t, editErr)
				require.NotEmpty(t, latest, "concurrent edit did not run")
				require.False(t, exposed.Load(), "a database command contained the stored note")
				require.False(t, bytes.Contains(raw, []byte(marker)), "receipt contained the stored note")
				var reply struct{ Data map[string]int }
				require.NoError(t, json.Unmarshal(raw, &reply))
				require.Equal(t, want, reply.Data)
				require.True(t, bytes.Equal(latest, read(key)), "changed record was not preserved")
				require.True(t, bytes.Equal(unselected, read(keep)), "unrelated record changed")
				if action == "batchDelete" {
					require.ErrorIs(t, coll.FindOne(ctx, bson.M{"cron_task_id": second}).Err(), mongo.ErrNoDocuments)
				} else {
					require.True(t, bytes.Equal(other, read(second)), "unselected second record changed")
				}
				t.Logf("POST %s http=200 business=409", path)
			})
		}
	}
}
