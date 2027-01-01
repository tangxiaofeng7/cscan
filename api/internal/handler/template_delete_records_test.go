package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"sync"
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

func TestRegisteredTemplateDeleteConflictMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	_, admin := a.account(t, "template-delete-owner", model.RoleSuperadmin)
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: "template-read", MenuPaths: []string{model.MenuScanTemplate}}))
	_, reader := a.account(t, "template-delete-reader", "template-read")
	coll := a.s.MongoDB.Collection("scan_template")
	const path = "/api/v1/task/template/delete"
	for _, change := range []string{"protected", "deleted", "edited"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			id := primitive.NewObjectID()
			selector := bson.M{"_id": id}
			// 旧模板没有内置标记和时间。记录内容只用于对照，删除回执不能包含原值。
			_, err := coll.InsertOne(ctx, bson.M{"_id": id, "name": "note", "config": "{}", "description": "token=private-delete-note"})
			require.NoError(t, err)
			var once sync.Once
			var changed bool
			var editErr error
			var latest bson.Raw
			monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
				if e.CommandName != "delete" || e.Command.Lookup("delete").StringValue() != coll.Name() {
					return
				}
				once.Do(func() {
					changed = true
					if change == "deleted" {
						_, editErr = coll.DeleteOne(ctx, selector)
						return
					}
					update := bson.M{"is_builtin": true}
					if change == "edited" {
						update = bson.M{"update_time": primitive.DateTime(1700000000000)}
					}
					latest, editErr = coll.FindOneAndUpdate(ctx, selector, bson.M{"$set": update},
						options.FindOneAndUpdate().SetReturnDocument(options.After)).Raw()
				})
			}}
			client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
			require.NoError(t, err)
			t.Cleanup(func() { closeFixtureClient(t, client) })
			a.s.ScanTemplateModel = model.NewScanTemplateModel(client.Database(a.s.MongoDB.Name()))
			remove := func(token string, status, code int) {
				t.Helper()
				var reply json.RawMessage
				a.check(t, token, http.MethodPost, path, bson.M{"id": id.Hex()}, status, code, &reply)
				require.NotContains(t, string(reply), "private-delete-note")
				t.Logf("POST %s http=%d business=%d", path, status, code)
			}
			remove("", 401, 401)
			remove(reader, 403, 403)
			require.False(t, changed)
			remove(admin, 200, 409)
			require.True(t, changed)
			require.NoError(t, editErr)
			if change == "deleted" {
				require.ErrorIs(t, coll.FindOne(ctx, selector).Err(), mongo.ErrNoDocuments)
				return
			}
			if change == "protected" {
				remove(admin, 200, 403)
			}
			after, err := coll.FindOne(ctx, selector).Raw()
			require.NoError(t, err)
			require.True(t, bytes.Equal(latest, after))
		})
	}
}
