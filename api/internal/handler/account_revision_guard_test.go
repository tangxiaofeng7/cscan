package handler

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

func TestAccountRevisionGuardMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "revision-manager", model.RoleSuperadmin)
	users := a.s.MongoDB.Collection(model.UserCollection)
	seed := func(t *testing.T, action string) primitive.ObjectID {
		t.Helper()
		id := primitive.NewObjectID()
		status := model.StatusEnable
		if action == "approve" {
			status = "pending"
		}
		_, err := users.InsertOne(t.Context(), bson.M{
			"_id": id, "username": "member-" + id.Hex(), "status": status, "role": model.RoleUser,
			"avatar": "/static/avatars/original.png", "password": "private-placeholder",
			"email": "private-member@example.invalid", "phone": "private-phone", "scan_config": "private-setting",
		})
		require.NoError(t, err)
		return id
	}
	snapshot := func(t *testing.T, id primitive.ObjectID) bson.Raw {
		t.Helper()
		raw, err := users.FindOne(t.Context(), bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		return raw
	}
	revision := func(t *testing.T, id primitive.ObjectID) string {
		t.Helper()
		var raw json.RawMessage
		a.post(t, admin, "user/list", bson.M{"page": 1, "pageSize": 100}, 0, &raw)
		require.False(t, bytes.Contains(raw, []byte("private-")), "directory exposed a private field")
		var reply struct {
			Total int
			List  []struct{ ID, Username, Revision string }
		}
		require.NoError(t, json.Unmarshal(raw, &reply))
		require.Len(t, reply.List, reply.Total)
		var found string
		for _, row := range reply.List {
			require.Regexp(t, "^[0-9a-f]{64}$", row.Revision)
			require.NotEqual(t, row.ID, row.Revision)
			require.False(t, strings.Contains(row.Revision, row.Username), "revision exposes the username")
			if row.ID == id.Hex() {
				found = row.Revision
			}
		}
		require.NotEmpty(t, found)
		return found
	}
	request := func(action string, id primitive.ObjectID) bson.M {
		body := bson.M{"id": id.Hex()}
		switch action {
		case "update":
			body["username"], body["status"] = "edited-"+id.Hex(), model.StatusEnable
			body["role"], body["avatar"] = model.RoleUser, "/static/avatars/original.png"
		case "approve":
			body["status"] = model.StatusEnable
		case "resetPassword":
			body["newPassword"] = "private-Aa1-" + primitive.NewObjectID().Hex()
		}
		return body
	}
	reject := func(t *testing.T, action string, id primitive.ObjectID, body any, code int) {
		t.Helper()
		before := snapshot(t, id)
		var reply json.RawMessage
		a.post(t, admin, "user/"+action, body, code, &reply)
		require.True(t, bytes.Equal(before, snapshot(t, id)), "rejected write changed the account")
		for _, marker := range []string{"private-", id.Hex(), "concurrent-", "edited-"} {
			require.False(t, bytes.Contains(reply, []byte(marker)), "rejection echoed account or request data")
		}
	}
	concurrentChange := func(t *testing.T, id primitive.ObjectID, field, value string) {
		t.Helper()
		// Change just this field after the page read. No timestamp or session counter changes.
		result, err := users.UpdateOne(t.Context(), bson.M{"_id": id}, bson.M{"$set": bson.M{field: value}})
		require.NoError(t, err)
		require.EqualValues(t, 1, result.ModifiedCount)
	}

	t.Run("current update and stale replay", func(t *testing.T) {
		id := seed(t, "update")
		body := request("update", id)
		current := revision(t, id)
		body["revision"] = current
		a.post(t, admin, "user/update", body, 0, nil)
		require.Equal(t, body["username"], snapshot(t, id).Lookup("username").StringValue())
		require.NotEqual(t, current, revision(t, id))
		body["username"] = "private-other-draft"
		reject(t, "update", id, body, 409)
	})

	for _, change := range []struct{ field, value string }{
		{"username", "concurrent-name"}, {"role", "concurrent-reviewer"},
		{"avatar", "/static/avatars/concurrent-avatar.png"}, {"status", model.StatusDisable},
	} {
		t.Run("stale update/"+change.field, func(t *testing.T) {
			id := seed(t, "update")
			body := request("update", id)
			body["revision"] = revision(t, id)
			concurrentChange(t, id, change.field, change.value)
			reject(t, "update", id, body, 409)
		})
	}

	for _, action := range []string{"approve", "delete", "resetPassword"} {
		t.Run("stale "+action, func(t *testing.T) {
			id := seed(t, action)
			body := request(action, id)
			body["revision"] = revision(t, id)
			concurrentChange(t, id, "username", "concurrent-"+id.Hex())
			reject(t, action, id, body, 409)
			body["revision"] = revision(t, id)
			a.post(t, admin, "user/"+action, body, 0, nil)
			switch action {
			case "approve":
				require.Equal(t, model.StatusEnable, snapshot(t, id).Lookup("status").StringValue())
			case "delete":
				require.ErrorIs(t, users.FindOne(t.Context(), bson.M{"_id": id}).Err(), mongo.ErrNoDocuments)
			case "resetPassword":
				require.EqualValues(t, 1, snapshot(t, id).Lookup("session_version").AsInt64())
				require.NotEqual(t, body["revision"], revision(t, id))
				reject(t, action, id, body, 409)
			}
		})
	}

	for _, action := range []string{"update", "approve", "delete", "resetPassword"} {
		t.Run("revision input/"+action, func(t *testing.T) {
			id := seed(t, action)
			for _, bad := range []struct {
				name  string
				value any
			}{
				{"empty", ""}, {"blank", " "}, {"null", nil}, {"number", 42},
				{"short", strings.Repeat("a", 63)}, {"upper", strings.Repeat("A", 64)},
				{"invalid", strings.Repeat("g", 64)}, {"long", strings.Repeat("a", 65)},
			} {
				t.Run(bad.name, func(t *testing.T) {
					body := request(action, id)
					body["revision"] = bad.value
					reject(t, action, id, body, 400)
				})
			}
			t.Run("duplicate", func(t *testing.T) {
				body := request(action, id)
				body["revision"] = revision(t, id)
				raw, err := json.Marshal(body)
				require.NoError(t, err)
				value, err := json.Marshal(body["revision"])
				require.NoError(t, err)
				// Two identical valid fields must not silently collapse into a single selection.
				duplicate := json.RawMessage(string(raw[:len(raw)-1]) + `,"revision":` + string(value) + "}")
				reject(t, action, id, duplicate, 400)
			})
			t.Run("legacy omission", func(t *testing.T) {
				a.post(t, admin, "user/"+action, request(action, id), 0, nil)
			})
		})
	}
}
