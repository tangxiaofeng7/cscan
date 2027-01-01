package handler

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRegisteredDraftRenameMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	for _, role := range []*model.Role{
		{Name: "draft-editor", MenuPaths: []string{"/task/edit/:id"}},
		{Name: "draft-reader", MenuPaths: []string{model.MenuTask}},
	} {
		require.NoError(t, a.s.RoleModel.Insert(ctx, role))
	}
	_, editor := a.account(t, "draft-author", "draft-editor")
	_, reader := a.account(t, "draft-viewer", "draft-reader")

	// Insert a saved draft directly. No task creation or execution is involved.
	const path = "task/update"
	const invalidID = "private-invalid-draft-id"
	const savedConfig = "opaque-private-draft-settings"
	const revision = int64(7)
	id := primitive.NewObjectID()
	at := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	records := a.s.GetMainTaskModel().Collection()
	_, err := records.InsertOne(ctx, bson.M{
		"_id": id, "task_id": "saved-draft", "name": "原名称",
		"status": "CREATED", "archived": false, "draft_revision": revision,
		"create_time": at, "update_time": at, "config": savedConfig,
		"tags": bson.A{"保留标签"}, "org_id": "saved-group", "legacy_value": nil,
	})
	require.NoError(t, err)
	snapshot := func() bson.Raw {
		t.Helper()
		row, err := records.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		return row
	}
	check := func(token string, input bson.M, status, code int) {
		t.Helper()
		before := snapshot()
		var raw json.RawMessage
		a.check(t, token, http.MethodPost, "/api/v1/"+path, input, status, code, &raw)
		require.False(t, bytes.Contains(raw, []byte(invalidID)))
		require.False(t, bytes.Contains(raw, []byte(savedConfig)))
		after := snapshot()
		if code != 0 {
			require.True(t, bytes.Equal(before, after), "rejected rename changed the draft")
		} else {
			// A successful rename may only change the name, version and timestamp.
			var want, got bson.M
			require.NoError(t, bson.Unmarshal(before, &want))
			require.NoError(t, bson.Unmarshal(after, &got))
			require.Equal(t, bson.TypeDateTime, after.Lookup("update_time").Type)
			require.True(t, after.Lookup("update_time").Time().After(at))
			want["name"] = "新名称"
			want["draft_revision"] = revision + 1
			want["update_time"] = got["update_time"]
			require.Equal(t, want, got)
		}
		t.Logf("POST /api/v1/%s http=%d business=%d", path, status, code)
	}
	rename := bson.M{"id": id.Hex(), "name": "  新名称  ", "draftRevision": revision}
	check("", rename, 401, 401)
	check(reader, rename, 403, 403)
	check(editor, bson.M{"id": id.Hex(), "name": "缺少版本"}, 200, 409)
	check(editor, bson.M{"id": id.Hex(), "name": "　 ", "draftRevision": revision}, 200, 400)
	check(editor, rename, 200, 0)
	check(editor, bson.M{"id": id.Hex(), "name": "过期改名", "draftRevision": revision}, 200, 409)
	check(editor, bson.M{"id": invalidID, "name": "无效编号", "draftRevision": revision + 1}, 200, 400)
	check(editor, bson.M{"id": primitive.NilObjectID.Hex(), "name": "空编号", "draftRevision": revision + 1}, 200, 400)

	// At the counter limit there is no representable next version.
	_, err = records.UpdateByID(ctx, id, bson.M{"$set": bson.M{"draft_revision": int64(math.MaxInt64)}})
	require.NoError(t, err)
	check(editor, bson.M{"id": id.Hex(), "name": "版本已满", "draftRevision": int64(math.MaxInt64)}, 200, 409)
}
