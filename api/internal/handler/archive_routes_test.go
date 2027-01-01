package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRegisteredTaskArchiveMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	for _, role := range []model.Role{
		{Name: model.RoleAdmin, MenuPaths: []string{model.MenuTask}},
		{Name: "archive-reader", MenuPaths: []string{model.MenuTask}},
		{Name: "archive-denied", MenuPaths: []string{}, IsSuperadmin: true},
	} {
		require.NoError(t, a.s.RoleModel.Insert(ctx, &role))
	}
	operator, admin := a.account(t, "archive-admin", model.RoleAdmin)
	_, reader := a.account(t, "archive-reader", "archive-reader")
	_, denied := a.account(t, "archive-denied", "archive-denied")
	tasks := a.s.GetMainTaskModel().Collection()
	first, second := primitive.NewObjectID(), primitive.NewObjectID()
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Millisecond)
	_, err := tasks.InsertMany(ctx, []any{
		bson.M{"_id": first, "task_id": "first", "status": "PARTIAL", "update_time": at},
		bson.M{"_id": second, "task_id": "second", "status": "COMPLETED", "archived": false, "update_time": at},
	})
	require.NoError(t, err)
	records := func() []bson.Raw {
		t.Helper()
		var rows []bson.Raw
		for _, id := range []primitive.ObjectID{first, second} {
			row, err := tasks.FindOne(ctx, bson.M{"_id": id}).Raw()
			require.NoError(t, err)
			rows = append(rows, row)
		}
		return rows
	}
	verify := func(session, path string, body any, status, code int, out any) {
		t.Helper()
		before := records()
		var reply json.RawMessage
		a.check(t, session, http.MethodPost, "/api/v1/task/"+path, body, status, code, &reply)
		if code != 0 || path == "list" || path == "detail" || path == "stat" {
			require.Equal(t, before, records(), path)
		}
		for _, hidden := range []string{operator.Id.Hex(), "actor_id", "operation_id", "archive_changed_by"} {
			require.False(t, bytes.Contains(reply, []byte(hidden)), "internal audit field in %s", path)
		}
		if out != nil {
			require.NoError(t, json.Unmarshal(reply, out))
		}
		t.Logf("POST /api/v1/task/%s http=%d business=%d", path, status, code)
	}
	single := bson.M{"id": first.Hex()}
	one := bson.M{"ids": []string{first.Hex()}}
	both := bson.M{"ids": []string{first.Hex(), second.Hex()}}
	check := func(archived bool, changes int) {
		t.Helper()
		var detail types.MainTaskDetailResp
		verify(reader, "detail", single, 200, 0, &detail)
		require.Equal(t, first.Hex(), detail.Data.Id)
		require.Equal(t, "PARTIAL", detail.Data.Status)
		require.Equal(t, archived, detail.Data.Archived)
		require.Equal(t, !archived, detail.Data.Archivable)
		history := detail.Data.ArchiveHistory
		require.NotNil(t, history)
		require.EqualValues(t, changes, history.RecordedCount)
		require.Len(t, history.Events, changes)
		expected := archived
		for _, event := range history.Events {
			require.Equal(t, expected, event.ToArchived)
			require.NotEqual(t, event.FromArchived, event.ToArchived)
			expected = event.FromArchived
		}
		var list types.MainTaskListResp
		verify(reader, "list", bson.M{"archived": archived}, 200, 0, &list)
		require.Len(t, list.List, 2)
		for _, row := range list.List {
			require.Nil(t, row.ArchiveHistory)
			require.Equal(t, archived, row.Archived)
		}
		var stat types.TaskStatResp
		verify(reader, "stat", bson.M{}, 200, 0, &stat)
		require.Empty(t, stat.Unavailable)
		if archived {
			require.Zero(t, stat.Total)
		} else {
			require.Equal(t, 2, stat.Total)
			require.Equal(t, 1, stat.Partial)
			require.Equal(t, 1, stat.Completed)
		}
		for _, row := range records() {
			require.True(t, row.Lookup("update_time").Time().Equal(at))
			if changes > 0 {
				require.Equal(t, operator.Id.Hex(), row.Lookup("archive_changed_by").StringValue())
				require.EqualValues(t, changes, row.Lookup("archive_change_count").AsInt64())
			}
		}
	}
	for _, path := range []string{"archive", "restore", "delete", "batchDelete"} {
		body := both
		if path == "delete" {
			body = single
		}
		verify("", path, body, 401, 401, nil)
		verify(reader, path, body, 403, 403, nil)
		verify(denied, path, body, 403, 403, nil)
		verify(admin, path, bson.M{"id": first.Hex(), "ids": both["ids"]}, 200, 400, nil)
	}
	verify(denied, "detail", single, 403, 403, nil)
	verify(denied, "stat", bson.M{}, 403, 403, nil)
	verify(reader, "detail", bson.M{"id": primitive.NewObjectID().Hex()}, 200, 404, nil)
	check(false, 0)
	verify(admin, "archive", both, 200, 0, nil)
	verify(admin, "archive", both, 200, 409, nil)
	check(true, 1)
	verify(admin, "restore", both, 200, 0, nil)
	verify(admin, "restore", both, 200, 409, nil)
	check(false, 2)
	verify(admin, "delete", single, 200, 0, nil)
	verify(admin, "delete", single, 200, 409, nil)
	verify(admin, "batchDelete", both, 200, 409, nil)
	verify(admin, "restore", one, 200, 0, nil)
	verify(admin, "batchDelete", both, 200, 0, nil)
	verify(admin, "batchDelete", both, 200, 409, nil)
	// The first record also went through single-record archive and restore.
	want := []int{5, 3}
	for i, row := range records() {
		require.True(t, row.Lookup("archived").Boolean())
		require.EqualValues(t, want[i], row.Lookup("archive_change_count").AsInt64())
	}
}
