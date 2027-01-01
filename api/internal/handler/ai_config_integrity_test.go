package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/golang-jwt/jwt/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Exercise only the two registered configuration routes. The address is
// inert metadata, and no model or connection checks are requested.
func TestAIConfigIntegrityMongo(t *testing.T) {
	const (
		get         = "/api/v1/ai/config/get"
		save        = "/api/v1/ai/config/save"
		address     = "https://offline-config.invalid/v1"
		storageKey  = "synthetic-storage-material"
		existingKey = "synthetic-existing-value"
		newKey      = "synthetic-replacement-value"
	)
	a := newManagementAPI(t)
	a.s.Config.AIConfigKey = storageKey
	// Use the superadmin already seeded by the isolated management fixture.
	owner, err := a.s.UserModel.FindByUsername(t.Context(), "operator")
	require.NoError(t, err)
	require.NotNil(t, owner)
	require.Equal(t, model.RoleSuperadmin, owner.Role)
	admin, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"userId": owner.Id.Hex(), "username": owner.Username, "role": owner.Role,
		"sessionVersion": owner.SessionVersion, "exp": time.Now().Add(time.Hour).Unix(),
	}).SignedString([]byte(a.s.Config.Auth.AccessSecret))
	require.NoError(t, err)

	parentCtx := t.Context()
	coll := a.s.MongoDB.Collection("api_config")
	filter := bson.M{"platform": "ai"}
	snapshot := func(t *testing.T) []bson.Raw {
		t.Helper()
		cursor, err := coll.Find(t.Context(), filter, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var rows []bson.Raw
		require.NoError(t, cursor.All(t.Context(), &rows))
		return rows
	}
	isolate := func(t *testing.T) {
		t.Helper()
		require.Empty(t, snapshot(t))
		t.Cleanup(func() {
			// The parent context outlives the individual subtest.
			_, err := coll.DeleteMany(parentCtx, filter)
			require.NoError(t, err)
		})
	}
	seed := func(t *testing.T, status, revision string) string {
		t.Helper()
		id := primitive.NewObjectID()
		doc := bson.M{
			"_id": id, "platform": "ai", "status": status, "secret": existingKey,
			"key": "openai|" + address + "|original-model",
		}
		if revision != "" {
			doc["revision"] = revision
		}
		_, err := coll.InsertOne(t.Context(), doc)
		require.NoError(t, err)
		return id.Hex()
	}
	form := func() bson.M {
		return bson.M{"protocol": "openai", "baseUrl": address, "model": "edited-model", "apiKey": newKey}
	}
	type view struct {
		ID, Revision, Status, Protocol, BaseURL, Model, APIKey, CreateTime, UpdateTime string
		HasAPIKey                                                                      bool
	}
	type reply struct {
		Code     *int
		Revision string
		Data     *view
	}
	call := func(t *testing.T, token, path string, input bson.M, code int) reply {
		t.Helper()
		before := snapshot(t)
		payload, err := json.Marshal(input)
		require.NoError(t, err)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		status := http.StatusUnauthorized
		if token != "" {
			status = http.StatusOK
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		a.app.Serve(w, req)
		assert.Equal(t, status, w.Code)
		assert.Contains(t, w.Header().Get("Cache-Control"), "no-store")
		for _, private := range []string{storageKey, existingKey, newKey, admin, "sealed_secret", "sealedSecret"} {
			assert.False(t, bytes.Contains(w.Body.Bytes(), []byte(private)), "private configuration in response")
		}
		if path == get || code != 0 {
			after := snapshot(t)
			if assert.Len(t, after, len(before)) {
				for i := range before {
					assert.True(t, bytes.Equal(before[i], after[i]), "read or rejected request changed a record")
				}
			}
		}
		var out reply
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		require.NotNil(t, out.Code)
		assert.Equal(t, code, *out.Code)
		if code != 0 {
			assert.Empty(t, out.Revision)
			assert.Nil(t, out.Data)
		} else if path == save {
			assert.Regexp(t, "^[0-9a-f]{24}$", out.Revision)
			rows := snapshot(t)
			require.Len(t, rows, 1)
			assert.Equal(t, out.Revision, rows[0].Lookup("revision").StringValue())
			for _, private := range []string{existingKey, newKey, storageKey} {
				assert.False(t, bytes.Contains(rows[0], []byte(private)), "plaintext credential in saved record")
			}
		} else {
			require.NotNil(t, out.Data)
			assert.Empty(t, out.Data.APIKey)
		}
		return out
	}
	read := func(t *testing.T) *view {
		t.Helper()
		return call(t, admin, get, bson.M{}, 0).Data
	}

	t.Run("anonymous read and save", func(t *testing.T) {
		isolate(t)
		seed(t, model.StatusEnable, "")
		call(t, "", get, bson.M{}, 401)
		call(t, "", save, form(), 401)
	})
	for _, mode := range []string{"omitted", "empty"} {
		t.Run("create with "+mode+" identity", func(t *testing.T) {
			isolate(t)
			blank := read(t)
			assert.Equal(t, model.StatusEnable, blank.Status)
			assert.Empty(t, blank.ID)
			assert.Empty(t, blank.Revision)
			assert.False(t, blank.HasAPIKey)
			input := form()
			if mode == "empty" {
				input["id"], input["revision"] = "", ""
			}
			created := call(t, admin, save, input, 0)
			current := read(t)
			assert.Equal(t, snapshot(t)[0].Lookup("_id").ObjectID().Hex(), current.ID)
			assert.Equal(t, created.Revision, current.Revision)
			assert.True(t, current.HasAPIKey)
			assert.Equal(t, "edited-model", current.Model)
			assert.Equal(t, address, current.BaseURL)
			_, sealed, ok := snapshot(t)[0].Lookup("sealed_secret").BinaryOK()
			assert.True(t, ok && len(sealed) > 0)
			call(t, admin, save, input, 409)
		})
	}
	t.Run("read legacy identity then edit and clear with current revision", func(t *testing.T) {
		isolate(t)
		id := seed(t, model.StatusEnable, "")
		before := read(t)
		assert.Equal(t, id, before.ID)
		assert.Equal(t, "initial", before.Revision)
		assert.True(t, before.HasAPIKey)
		input := form()
		input["id"], input["revision"], input["apiKey"] = before.ID, before.Revision, ""
		edited := call(t, admin, save, input, 0)
		current := read(t)
		assert.Equal(t, id, current.ID)
		assert.Equal(t, edited.Revision, current.Revision)
		assert.NotEqual(t, before.Revision, current.Revision)
		assert.True(t, current.HasAPIKey)
		assert.Equal(t, "edited-model", current.Model)
		call(t, admin, save, input, 409)
		input["revision"], input["clearApiKey"] = current.Revision, true
		cleared := call(t, admin, save, input, 0)
		assert.NotEqual(t, current.Revision, cleared.Revision)
		latest := read(t)
		assert.Equal(t, cleared.Revision, latest.Revision)
		assert.False(t, latest.HasAPIKey)
		_, sealed, _ := snapshot(t)[0].Lookup("sealed_secret").BinaryOK()
		assert.Empty(t, sealed)
	})

	for _, tc := range []struct {
		name string
		code int
		edit func(bson.M)
	}{
		{"old form", 409, func(m bson.M) {
			delete(m, "id")
			delete(m, "revision")
		}},
		{"blind write", 409, func(m bson.M) { m["id"], m["revision"] = "", "" }},
		{"missing id", 409, func(m bson.M) { delete(m, "id") }},
		{"missing revision", 409, func(m bson.M) { delete(m, "revision") }},
		{"wrong id", 409, func(m bson.M) { m["id"] = primitive.NewObjectID().Hex() }},
		{"stale overwrite", 409, func(m bson.M) { m["revision"] = primitive.NewObjectID().Hex() }},
		{"stale clear", 409, func(m bson.M) { m["revision"], m["apiKey"], m["clearApiKey"] = "initial", "", true }},
		{"blank key", 400, func(m bson.M) { m["apiKey"] = " \t " }},
		{"masked key", 400, func(m bson.M) { m["apiKey"] = "****" }},
		{"partial key mask", 400, func(m bson.M) { m["apiKey"] = "abcd****wxyz" }},
		{"padded mask", 400, func(m bson.M) { m["apiKey"] = "  **** " }},
		{"clear and replace", 400, func(m bson.M) { m["clearApiKey"] = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolate(t)
			rev := primitive.NewObjectID().Hex()
			id := seed(t, model.StatusEnable, rev)
			input := form()
			input["id"], input["revision"] = id, rev
			tc.edit(input)
			call(t, admin, save, input, tc.code)
		})
	}

	t.Run("disabled row exposes only status and cannot be reactivated", func(t *testing.T) {
		isolate(t)
		rev := primitive.NewObjectID().Hex()
		id := seed(t, model.StatusDisable, rev)
		disabled := read(t)
		assert.True(t, *disabled == (view{Status: model.StatusDisable}), "unexpected disabled configuration data")
		input := form()
		call(t, admin, save, input, 409)
		input["id"], input["revision"] = id, rev
		call(t, admin, save, input, 409)
	})
	for _, status := range []string{model.StatusEnable, model.StatusDisable} {
		t.Run("duplicate with second row "+status, func(t *testing.T) {
			isolate(t)
			rev := primitive.NewObjectID().Hex()
			id := seed(t, model.StatusEnable, rev)
			seed(t, status, primitive.NewObjectID().Hex())
			call(t, admin, get, bson.M{}, 409)
			input := form()
			input["id"], input["revision"] = id, rev
			call(t, admin, save, input, 409)
		})
	}
}
