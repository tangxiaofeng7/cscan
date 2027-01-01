package task

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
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

// Only synthetic, disabled records in a disposable loopback database.
// The HTTP handlers run in process with no listener, cache or other services.
func openPlanRecordsMongo(t testing.TB) (context.Context, *mongo.Database, *mongo.Database) {
	t.Helper()
	return openMonitoredPlanRecordsMongo(t, nil)
}

func openMonitoredPlanRecordsMongo(t testing.TB, monitor *event.CommandMonitor) (context.Context, *mongo.Database, *mongo.Database) {
	t.Helper()
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	name := "cscan_test_cron_names_" + primitive.NewObjectID().Hex()
	open := func(monitor *event.CommandMonitor) *mongo.Database {
		t.Helper()
		client, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://"+net.JoinHostPort("127.0.0.1", port)).SetDirect(true).SetMonitor(monitor))
		require.NoError(t, err)
		t.Cleanup(func() {
			cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
			defer stop()
			if err := client.Disconnect(cleanup); err != nil {
				t.Errorf("disconnect disposable client: %v", err)
			}
		})
		return client.Database(name)
	}
	db, peer := open(monitor), open(nil)
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := db.Drop(cleanup); err != nil {
			t.Errorf("drop disposable database: %v", err)
		}
	})
	return ctx, db, peer
}

func TestCronNamePreservationMongo(t *testing.T) {
	ctx, db, peer := openPlanRecordsMongo(t)
	records := db.Collection("cron_task")
	editors := []*model.CronTaskModel{model.NewCronTaskModel(db), model.NewCronTaskModel(peer)}

	t.Run("rename checks both the detail revision and current role permissions", func(t *testing.T) {
		uid := primitive.NewObjectID()
		role := "fixture-editor"
		id := "fixture-" + primitive.NewObjectID().Hex()
		_, err := db.Collection(model.UserCollection).InsertOne(ctx, bson.M{
			"_id": uid, "role": role, "status": model.StatusEnable,
		})
		require.NoError(t, err)
		roles := db.Collection(model.RoleCollection)
		_, err = roles.InsertOne(ctx, bson.M{
			"name": role, "menu_paths": bson.A{"/cron-task", "/cron-task/edit/:id"},
		})
		require.NoError(t, err)
		_, err = records.InsertOne(ctx, bson.M{
			"_id": primitive.NewObjectID(), "cron_task_id": id, "name": "原名称",
			"task_type": "scan", "status": "disable",
		})
		require.NoError(t, err)
		s := &svc.ServiceContext{
			MongoDB: db, CronTaskModel: editors[0],
			UserModel: model.NewUserModel(db), RoleModel: model.NewRoleModel(db),
		}
		userCtx := context.WithValue(ctx, middleware.UserIdKey, uid.Hex())
		userCtx = context.WithValue(userCtx, middleware.RoleKey, role)
		post := func(handler http.HandlerFunc, path string, input any, status int, output any) {
			t.Helper()
			body, err := json.Marshal(input)
			require.NoError(t, err)
			req := httptest.NewRequestWithContext(userCtx, http.MethodPost, path, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			handler(w, req)
			require.Equal(t, status, w.Code, w.Body.String())
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), output))
		}
		detail := func(wantName string) string {
			t.Helper()
			var resp struct {
				Code int           `json:"code"`
				Data *CronTaskItem `json:"data"`
			}
			const path = "/api/v1/task/cron/detail"
			handler := middleware.ConsoleAccess(http.MethodPost, path, s.ConsoleRole, false, CronTaskDetailHandler(s))
			post(handler, path, map[string]string{"id": id}, http.StatusOK, &resp)
			require.Zero(t, resp.Code)
			require.NotNil(t, resp.Data)
			require.Equal(t, id, resp.Data.Id)
			require.Equal(t, wantName, resp.Data.Name)
			require.Equal(t, "disable", resp.Data.Status)
			require.NotEmpty(t, resp.Data.NameRevision)
			require.Regexp(t, "^[0-9a-f]{64}$", resp.Data.NameRevision)
			require.Regexp(t, "^[0-9a-f]{64}$", resp.Data.EditRevision)
			require.NotEqual(t, resp.Data.NameRevision, resp.Data.EditRevision)
			current, err := editors[1].FindRecordForEdit(ctx, id)
			require.NoError(t, err)
			require.NotNil(t, current)
			require.Equal(t, current.Record.NameRevision(), resp.Data.NameRevision)
			require.Equal(t, current.EditRevision(), resp.Data.EditRevision)
			return resp.Data.NameRevision
		}
		rename := func(revision, next string, status, code int) {
			t.Helper()
			var resp types.BaseResp
			post(CronTaskRenameHandler(s), "/api/v1/task/cron/rename", map[string]string{
				"id": id, "name": next, "nameRevision": revision,
			}, status, &resp)
			require.Equal(t, code, resp.Code, resp.Msg)
		}
		initial := detail("原名称")
		rename(initial, "新名称", http.StatusOK, 0)
		current := detail("新名称")
		require.NotEqual(t, initial, current)
		rename(initial, "过期更改", http.StatusOK, 409)
		require.Equal(t, current, detail("新名称"))

		changed, err := roles.UpdateOne(ctx, bson.M{"name": role}, bson.M{"$set": bson.M{
			"menu_paths": bson.A{"/cron-task"},
		}})
		require.NoError(t, err)
		require.EqualValues(t, 1, changed.ModifiedCount)
		rename(current, "撤权后更改", http.StatusForbidden, 403)
		require.Equal(t, current, detail("新名称"))
	})

	for _, tc := range []struct {
		name      string
		timestamp bson.D
	}{
		{"missing update time", nil},
		{"null update time", bson.D{{Key: "update_time", Value: nil}}},
		{"existing update time", bson.D{{Key: "update_time", Value: time.Date(2024, 3, 2, 10, 0, 0, 0, time.UTC)}}},
		{"future update time", bson.D{{Key: "update_time", Value: time.Now().UTC().Add(24 * time.Hour).Truncate(time.Millisecond)}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := "fixture-" + primitive.NewObjectID().Hex()
			doc := bson.D{
				{Key: "_id", Value: primitive.NewObjectID()},
				{Key: "cron_task_id", Value: id},
				{Key: "name", Value: "原名称"},
				{Key: "task_type", Value: "scan"},
				{Key: "status", Value: "disable"},
				{Key: "config", Value: "  opaque-anonymous-placeholder\n"},
				{Key: "org_id", Value: "group-original"},
				{Key: "run_count", Value: int64(23)},
				{Key: "legacy_null", Value: nil},
				{Key: "legacy_details", Value: bson.D{
					{Key: "empty", Value: ""},
					{Key: "values", Value: bson.A{nil, int32(1), int64(1), false, bson.D{}, bson.A{}}},
					{Key: "bytes", Value: primitive.Binary{Subtype: 0, Data: []byte{3, 0, 1}}},
				}},
			}
			doc = append(doc, tc.timestamp...)
			_, err := records.InsertOne(ctx, doc)
			require.NoError(t, err)
			key := bson.M{"cron_task_id": id}
			read := func() bson.Raw {
				t.Helper()
				raw, err := records.FindOne(ctx, key).Raw()
				require.NoError(t, err)
				return raw
			}
			revision := func(editor *model.CronTaskModel) string {
				t.Helper()
				record, err := editor.FindByCronTaskId(ctx, id)
				require.NoError(t, err)
				require.NotNil(t, record)
				value := record.NameRevision()
				require.NotEmpty(t, value)
				return value
			}
			// Raw elements preserve nulls, field order, numeric widths and unknown fields.
			untouched := func(raw bson.Raw) []bson.RawElement {
				t.Helper()
				elements, err := raw.Elements()
				require.NoError(t, err)
				var values []bson.RawElement
				for _, element := range elements {
					if element.Key() != "name" && element.Key() != "update_time" {
						values = append(values, element)
					}
				}
				return values
			}
			conflict := func(stale string) {
				t.Helper()
				matched, err := editors[1].RenameRecord(ctx, id, stale, "过期名称")
				require.NoError(t, err)
				require.False(t, matched)
			}

			before := read()
			initial := revision(editors[0])
			require.Equal(t, initial, revision(editors[1]))
			type result struct {
				name    string
				updated bool
				err     error
			}
			start := make(chan struct{})
			results := make(chan result, len(editors))
			for i, editor := range editors {
				next := "更名-" + strconv.Itoa(i)
				go func() {
					<-start
					ok, err := editor.RenameRecord(ctx, id, initial, next)
					results <- result{next, ok, err}
				}()
			}
			close(start)
			a, b := <-results, <-results
			require.NoError(t, a.err)
			require.NoError(t, b.err)
			require.NotEqual(t, a.updated, b.updated, "exactly one edit should commit")
			if !a.updated {
				a = b
			}
			after := read()
			require.Equal(t, a.name, after.Lookup("name").StringValue())
			require.Equal(t, bson.TypeDateTime, after.Lookup("update_time").Type)
			require.NotEqual(t, before.Lookup("update_time"), after.Lookup("update_time"))
			require.Equal(t, untouched(before), untouched(after))
			current := revision(editors[0])
			require.NotEqual(t, initial, current)
			conflict(initial)
			require.Equal(t, after, read())

			deleted, err := records.DeleteOne(ctx, key)
			require.NoError(t, err)
			require.EqualValues(t, 1, deleted.DeletedCount)
			conflict(current)
			require.ErrorIs(t, records.FindOne(ctx, key).Err(), mongo.ErrNoDocuments)

			// Reusing the business ID, name and time must not revive a deleted record's revision.
			var replacement bson.D
			require.NoError(t, bson.Unmarshal(after, &replacement))
			for i, element := range replacement {
				if element.Key == "_id" {
					replacement[i].Value = primitive.NewObjectID()
				}
			}
			_, err = records.InsertOne(ctx, replacement)
			require.NoError(t, err)
			replaced := read()
			require.NotEqual(t, current, revision(editors[1]))
			conflict(current)
			require.Equal(t, replaced, read())
		})

		t.Run("record revision/"+tc.name, func(t *testing.T) {
			id := "fixture-" + primitive.NewObjectID().Hex()
			key := bson.M{"cron_task_id": id}
			doc := bson.D{
				{Key: "_id", Value: primitive.NewObjectID()},
				{Key: "cron_task_id", Value: id},
				{Key: "name", Value: "原名称"},
				{Key: "task_type", Value: "scan"},
				{Key: "status", Value: "disable"},
				{Key: "legacy_note", Value: bson.D{
					{Key: "label", Value: "匿名附注甲"},
					{Key: "items", Value: bson.A{"$name", "$$ROOT", nil, int32(1), int64(2)}},
				}},
			}
			_, err := records.InsertOne(ctx, append(doc, tc.timestamp...))
			require.NoError(t, err)
			read := func() bson.Raw {
				t.Helper()
				raw, err := records.FindOne(ctx, key).Raw()
				require.NoError(t, err)
				return raw
			}
			snapshot := func(editor *model.CronTaskModel) *model.CronRecordSnapshot {
				t.Helper()
				s, err := editor.FindRecordForEdit(ctx, id)
				require.NoError(t, err)
				require.NotNil(t, s)
				require.Equal(t, "disable", s.Record.Status)
				require.Regexp(t, "^[0-9a-f]{64}$", s.EditRevision())
				return s
			}
			rename := func(name string) bson.M {
				return bson.M{"name": name, "task_type": "scan"}
			}
			reject := func(old *model.CronRecordSnapshot, revision string) {
				t.Helper()
				ok, err := editors[0].UpdateRecordIfCurrent(ctx, old, revision, rename("过期名称"))
				require.NoError(t, err)
				require.False(t, ok)
			}

			// An unknown annotation changes between the read and the conditional
			// write, even though the name and timestamp are unchanged.
			initial := snapshot(editors[0])
			before := read()
			reject(initial, "")
			reject(initial, initial.Record.NameRevision())
			require.Equal(t, before, read())
			changed, err := records.UpdateOne(ctx, key, bson.M{"$set": bson.M{"legacy_note.label": "匿名附注乙"}})
			require.NoError(t, err)
			require.EqualValues(t, 1, changed.ModifiedCount)
			annotated := read()
			require.Equal(t, before.Lookup("update_time"), annotated.Lookup("update_time"))
			first := snapshot(editors[0])
			require.Equal(t, initial.Record.NameRevision(), first.Record.NameRevision())
			require.NotEqual(t, initial.EditRevision(), first.EditRevision())
			reject(initial, initial.EditRevision())
			reject(first, initial.EditRevision())
			require.Equal(t, annotated, read())

			// Both editors have the same version before independently refreshed
			// display fields change. Exactly one conditional name write can win.
			second := snapshot(editors[1])
			revision := first.EditRevision()
			require.Equal(t, revision, second.EditRevision())
			display := bson.M{"run_count": int64(27), "last_run_time": "展示甲", "next_run_time": "展示乙"}
			changed, err = records.UpdateOne(ctx, key, bson.M{"$set": display})
			require.NoError(t, err)
			require.EqualValues(t, 1, changed.ModifiedCount)
			require.Equal(t, revision, snapshot(editors[1]).EditRevision())
			refreshed := read()
			type result struct {
				name string
				ok   bool
				err  error
			}
			start := make(chan struct{})
			results := make(chan result, 2)
			for i, old := range []*model.CronRecordSnapshot{first, second} {
				go func() {
					<-start
					next := "并发更名-" + strconv.Itoa(i)
					ok, err := editors[i].UpdateRecordIfCurrent(ctx, old, revision, rename(next))
					results <- result{next, ok, err}
				}()
			}
			close(start)
			a, b := <-results, <-results
			require.NoError(t, a.err)
			require.NoError(t, b.err)
			require.NotEqual(t, a.ok, b.ok)
			if !a.ok {
				a = b
			}
			current := snapshot(editors[0])
			require.Equal(t, a.name, current.Record.Name)
			require.True(t, current.Record.UpdateTime.After(first.Record.UpdateTime))
			require.NotEqual(t, revision, current.EditRevision())
			after := read()
			for _, k := range []string{"_id", "cron_task_id", "status", "task_type", "legacy_note", "run_count", "last_run_time", "next_run_time"} {
				require.Equal(t, refreshed.Lookup(k), after.Lookup(k), k)
			}
			reject(second, revision)
			reject(current, revision)
			require.Equal(t, after, read())

			deleted, err := records.DeleteOne(ctx, key)
			require.NoError(t, err)
			require.EqualValues(t, 1, deleted.DeletedCount)
			reject(current, current.EditRevision())
			require.ErrorIs(t, records.FindOne(ctx, key).Err(), mongo.ErrNoDocuments)
			var replacement bson.D
			require.NoError(t, bson.Unmarshal(after, &replacement))
			for i, element := range replacement {
				if element.Key == "_id" {
					replacement[i].Value = primitive.NewObjectID()
				}
			}
			_, err = records.InsertOne(ctx, replacement)
			require.NoError(t, err)
			recreated := snapshot(editors[1])
			require.NotEqual(t, current.EditRevision(), recreated.EditRevision())
			replaced := read()
			reject(current, current.EditRevision())
			reject(recreated, current.EditRevision())
			require.Equal(t, replaced, read())
		})
	}
}
