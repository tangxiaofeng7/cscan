package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

func TestNotifyLocalStorageMongo(t *testing.T) {
	tmp := t.TempDir()
	for _, key := range []string{"APPDATA", "XDG_CONFIG_HOME", "HOME"} {
		t.Setenv(key, tmp)
	}
	root, err := os.UserConfigDir()
	require.NoError(t, err)
	rel, err := filepath.Rel(tmp, root)
	require.NoError(t, err)
	require.True(t, filepath.IsLocal(rel))
	path := filepath.Join(root, "cscan", notifyLocalKeyFile)
	db, ctx := testdb.Open(t), t.Context()
	store := NewNotifyConfigStore(db, "")
	const private = `{"password":"fixture-local"}`
	rows, err := store.FindAll(ctx)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.NoFileExists(t, path)
	require.ErrorIs(t, NewNotifyConfigStore(db, "  ").Insert(ctx, &NotifyConfig{Provider: "mock", Config: private}), ErrNotifyCredentialsUnavailable)
	require.NoFileExists(t, path)

	const n = 8
	var docs [n]NotifyConfig
	var results [n]error
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			docs[i] = NotifyConfig{Provider: "mock", Config: private}
			results[i] = store.Insert(ctx, &docs[i])
		})
	}
	wg.Wait()
	key, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Len(t, key, 32)
	require.NoFileExists(t, filepath.Join(root, "cscan", "proxy-node.key"))
	restarted := NewNotifyConfigStore(db, "")
	for i := range n {
		require.NoError(t, results[i])
		got, err := restarted.FindById(ctx, docs[i].Id.Hex())
		require.NoError(t, err)
		require.True(t, got != nil && !got.CredentialsUnavailable && got.Config == private)
	}
	original, err := store.FindById(ctx, docs[0].Id.Hex())
	require.NoError(t, err)
	for i := range n {
		wg.Go(func() {
			results[i] = store.UpdateChannel(ctx, original, bson.M{"config": private})
		})
	}
	wg.Wait()
	successes := 0
	for _, result := range results {
		if result == nil {
			successes++
		} else {
			require.ErrorIs(t, result, mongo.ErrNoDocuments)
		}
	}
	require.Equal(t, 1, successes)
	require.NoError(t, os.Remove(path))
	for _, broken := range [][]byte{nil, []byte("broken"), make([]byte, 32)} {
		if broken != nil {
			require.NoError(t, os.WriteFile(path, broken, 0600))
		}
		row, err := store.FindById(ctx, original.Id.Hex())
		require.NoError(t, err)
		require.True(t, row.CredentialsUnavailable && row.Config == "")
		require.ErrorIs(t, store.UpdateChannel(ctx, row, bson.M{"config": private}), ErrNotifyCredentialsUnavailable)
		if len(broken) != 32 {
			require.ErrorIs(t, store.Insert(ctx, &NotifyConfig{Provider: "other", Config: private}), ErrNotifyCredentialsUnavailable)
		}
		got, err := os.ReadFile(path)
		if broken == nil {
			require.True(t, errors.Is(err, os.ErrNotExist))
		} else {
			require.NoError(t, err)
			require.True(t, bytes.Equal(broken, got))
		}
	}
	require.NoError(t, os.WriteFile(path, key, 0600))
	row, err := store.FindById(ctx, original.Id.Hex())
	require.NoError(t, err)
	require.True(t, row.Config == private && !row.CredentialsUnavailable)
}

// Exercise storage only. All credentials are synthetic and no provider is invoked.
func TestNotifyStorageMongo(t *testing.T) {
	const (
		root   = "fixture-notification-root"
		first  = `{"server":"fixture.invalid","password":"fixture-password"}`
		second = `{"url":"https://fixture.invalid/token","headers":{"X-Test":"fixture-header"},"bodyTemplate":"fixture-body"}`
	)
	private := []string{"fixture-password", "fixture-header", "fixture-body", "fixture.invalid", root}
	db := testdb.Open(t)
	coll := db.Collection("notify_config")
	store := NewNotifyConfigStore(db, root)
	unkeyed := NewNotifyConfigModel(db)
	wrong := NewNotifyConfigStore(db, "fixture-different-root")
	raw := func(t *testing.T, id primitive.ObjectID) bson.Raw {
		t.Helper()
		doc, err := coll.FindOne(t.Context(), bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		return doc
	}
	read := func(t *testing.T, m *NotifyConfigModel, id primitive.ObjectID) *NotifyConfig {
		t.Helper()
		doc, err := m.FindById(t.Context(), id.Hex())
		require.NoError(t, err)
		require.NotNil(t, doc)
		require.Equal(t, id, doc.Id)
		data, err := json.Marshal(doc)
		require.NoError(t, err)
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(data, &fields))
		require.NotContains(t, fields, "config")
		require.NotContains(t, fields, "sealed_config")
		for _, token := range private {
			require.False(t, bytes.Contains(data, []byte(token)), "configuration disclosed by JSON")
		}
		return doc
	}
	var marker string
	check := func(t *testing.T, id primitive.ObjectID, want string) []byte {
		t.Helper()
		before := raw(t, id)
		for _, token := range private {
			require.False(t, bytes.Contains(before, []byte(token)), "plaintext in BSON")
		}
		value, ok := before.Lookup("config").StringValueOK()
		require.True(t, ok && value != "")
		if marker == "" {
			marker = value
		}
		require.Equal(t, marker, value)
		subtype, data, ok := before.Lookup("sealed_config").BinaryOK()
		require.True(t, ok && subtype == 0 && len(data) > 0)
		got := read(t, store, id)
		require.False(t, got.CredentialsUnavailable)
		require.True(t, got.Config == want, "configuration did not round-trip")
		require.True(t, bytes.Equal(before, raw(t, id)), "read modified the record")
		return data
	}

	t.Run("insert create edit and stale revision", func(t *testing.T) {
		ctx := t.Context()
		inserted := &NotifyConfig{Provider: "smtp", Config: first}
		require.NoError(t, store.Insert(ctx, inserted))
		check(t, inserted.Id, first)
		channel := &NotifyConfig{Provider: "webhook", Config: second}
		require.NoError(t, store.CreateChannel(ctx, channel))
		id := channel.Id
		original := check(t, id, second)
		require.ErrorIs(t, store.CreateChannel(ctx, &NotifyConfig{Provider: "webhook", Config: first}), mongo.ErrNoDocuments)
		loaded, err := store.FindByProvider(ctx, "webhook")
		require.NoError(t, err)
		require.NotNil(t, loaded)
		require.True(t, !loaded.CredentialsUnavailable && loaded.Config == second)
		require.NoError(t, store.UpdateChannel(ctx, loaded, bson.M{"config": first}))
		check(t, id, first)
		current := read(t, store, id)
		require.NotEqual(t, loaded.EditRevision(), current.EditRevision())
		before := raw(t, id)
		require.ErrorIs(t, store.UpdateChannel(ctx, loaded, bson.M{"config": second}), mongo.ErrNoDocuments)
		require.ErrorIs(t, store.Delete(ctx, loaded), mongo.ErrNoDocuments)
		require.True(t, bytes.Equal(before, raw(t, id)))
		require.NoError(t, store.UpdateChannel(ctx, current, bson.M{"config": second}))
		// Same provider, ID and plaintext. A new seal must use fresh randomness.
		require.False(t, bytes.Equal(original, check(t, id, second)))
		require.NoError(t, store.Delete(ctx, read(t, store, id)))
	})

	t.Run("legacy read then metadata migration", func(t *testing.T) {
		ctx := t.Context()
		id := primitive.NewObjectID()
		_, err := coll.InsertOne(ctx, bson.M{"_id": id, "provider": "legacy", "status": "enable", "config": first})
		require.NoError(t, err)
		before := raw(t, id)
		for _, m := range []*NotifyConfigModel{unkeyed, store} {
			got := read(t, m, id)
			require.True(t, !got.CredentialsUnavailable && got.Config == first)
		}
		require.True(t, bytes.Equal(before, raw(t, id)))
		legacy := read(t, store, id)
		require.NoError(t, store.UpdateChannel(ctx, legacy, bson.M{"name": "renamed"}))
		check(t, id, first)
		got := read(t, store, id)
		require.Equal(t, "renamed", got.Name)
		require.NotEmpty(t, got.Revision)
		require.ErrorIs(t, store.UpdateChannel(ctx, legacy, bson.M{"config": second}), mongo.ErrNoDocuments)
		check(t, id, first)
	})

	t.Run("unkeyed writes", func(t *testing.T) {
		ctx := t.Context()
		for _, write := range []func(context.Context, *NotifyConfig) error{unkeyed.Insert, unkeyed.CreateChannel} {
			require.ErrorIs(t, write(ctx, &NotifyConfig{Provider: "unkeyed", Config: first}), ErrNotifyCredentialsUnavailable)
		}
		n, err := coll.CountDocuments(ctx, bson.M{"provider": "unkeyed"})
		require.NoError(t, err)
		require.Zero(t, n)
	})

	t.Run("one unreadable channel does not prevent listing others", func(t *testing.T) {
		ctx := t.Context()
		good := &NotifyConfig{Provider: "readable", Config: second}
		bad := &NotifyConfig{Provider: "unreadable", Config: first}
		require.NoError(t, store.Insert(ctx, good))
		require.NoError(t, wrong.Insert(ctx, bad))
		checkList := func(t *testing.T, list func(context.Context) ([]NotifyConfig, error)) {
			t.Helper()
			rows, err := list(t.Context())
			require.NoError(t, err)
			var readable, unavailable bool
			for _, row := range rows {
				switch row.Id {
				case good.Id:
					readable = !row.CredentialsUnavailable && row.Config == second
				case bad.Id:
					unavailable = row.CredentialsUnavailable && row.Config == ""
				}
			}
			require.True(t, readable && unavailable)
		}
		checkList(t, store.FindAll)
		checkList(t, store.FindEnabled)
		_, err := coll.UpdateOne(ctx, bson.M{"_id": bad.Id}, bson.M{"$set": bson.M{"config": bson.M{"invalid": true}}})
		require.NoError(t, err)
		t.Run("malformed config in all", func(t *testing.T) { checkList(t, store.FindAll) })
		t.Run("malformed config in enabled", func(t *testing.T) { checkList(t, store.FindEnabled) })
	})

	for _, tc := range []struct {
		name  string
		model *NotifyConfigModel
		set   bson.M
	}{
		{"wrong key", wrong, nil},
		{"missing key", unkeyed, nil},
		{"different provider", store, bson.M{"provider": "other"}},
		{"different id", store, nil},
		{"different creation time", store, bson.M{"create_time": primitive.DateTime(1)}},
		{"numeric config", store, bson.M{"config": int32(7)}},
		{"object config", store, bson.M{"config": bson.M{"invalid": true}}},
		{"binary config", store, bson.M{"config": []byte(notifyConfigMarker)}},
		{"null config", store, bson.M{"config": nil}},
		{"mixed plaintext", store, bson.M{"config": second}},
		{"null with plaintext", store, bson.M{"config": second, "sealed_config": nil}},
		{"invalid type", store, bson.M{"sealed_config": "invalid"}},
		{"truncated", store, bson.M{"sealed_config": []byte{1, 2}}},
		{"damaged", store, nil},
		{"wrong subtype", store, nil},
		{"missing marker", store, nil},
		{"missing ciphertext", store, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			doc := &NotifyConfig{Provider: "fixture", Config: first}
			require.NoError(t, store.Insert(ctx, doc))
			id := doc.Id
			var saved bson.M
			require.NoError(t, bson.Unmarshal(raw(t, id), &saved))
			for k, v := range tc.set {
				saved[k] = v
			}
			switch tc.name {
			case "different id":
				id = primitive.NewObjectID()
				saved["_id"] = id
			case "damaged", "wrong subtype":
				binary := saved["sealed_config"].(primitive.Binary)
				if tc.name == "damaged" {
					binary.Data[len(binary.Data)-1] ^= 1
				} else {
					binary.Subtype = 0x80
				}
				saved["sealed_config"] = binary
			case "missing marker":
				delete(saved, "config")
			case "missing ciphertext":
				delete(saved, "sealed_config")
			}
			if tc.name == "different id" {
				_, err := coll.InsertOne(ctx, saved)
				require.NoError(t, err)
			} else {
				_, err := coll.ReplaceOne(ctx, bson.M{"_id": id}, saved)
				require.NoError(t, err)
			}
			before := raw(t, id)
			bad := read(t, tc.model, id)
			require.True(t, bad.CredentialsUnavailable && bad.Config == "")
			for _, update := range []bson.M{
				{"config": second}, {"status": "enable"}, {"status": "disable", "name": "changed"},
			} {
				require.ErrorIs(t, tc.model.UpdateChannel(ctx, bad, update), ErrNotifyCredentialsUnavailable)
			}
			require.True(t, bytes.Equal(before, raw(t, id)), "failed edit modified the record")
			require.NoError(t, tc.model.UpdateChannel(ctx, bad, bson.M{"status": "disable"}))
			after := raw(t, id)
			require.Equal(t, "disable", after.Lookup("status").StringValue())
			require.NotEqual(t, bad.Revision, after.Lookup("revision").StringValue())
			for _, field := range []string{"config", "sealed_config"} {
				require.True(t, before.Lookup(field).Equal(after.Lookup(field)), "disable changed %s", field)
			}
		})
	}
}
