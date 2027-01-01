package model

import (
	"bytes"
	"sync"
	"testing"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// All records are synthetic. This test only uses the disposable loopback database.
func TestPlatformCredentialsMongo(t *testing.T) {
	db := testdb.Open(t)
	store := NewAPIConfigModel(db)
	coll := db.Collection("api_config")
	const (
		master = "offline-fixture-root"
		key    = "offline-fixture-first"
		secret = "offline-fixture-second"
	)
	revision := func() string { return primitive.NewObjectID().Hex() }
	raw := func(t *testing.T, platform string) bson.Raw {
		t.Helper()
		doc, err := coll.FindOne(t.Context(), bson.M{"platform": platform}).Raw()
		require.NoError(t, err)
		return doc
	}
	check := func(t *testing.T, platform, rev, wantKey, wantSecret string) {
		t.Helper()
		doc := raw(t, platform)
		require.Equal(t, rev, doc.Lookup("revision").StringValue())
		for _, name := range []string{"key", "secret"} {
			value, ok := doc.Lookup(name).StringValueOK()
			require.True(t, ok && value == "", "unexpected stored %s", name)
		}
		for _, value := range []string{master, wantKey, wantSecret} {
			if value != "" {
				require.False(t, bytes.Contains(doc, []byte(value)), "plaintext in saved document")
			}
		}
		sealed, ok := doc.Lookup("sealed_credentials").DocumentOK()
		require.True(t, ok)
		require.EqualValues(t, 1, sealed.Lookup("version").AsInt64())
		_, data, ok := sealed.Lookup("data").BinaryOK()
		require.True(t, ok && len(data) > 0)
		require.Equal(t, wantKey != "", sealed.Lookup("has_key").Boolean())
		require.Equal(t, wantSecret != "", sealed.Lookup("has_secret").Boolean())
		loaded, err := store.FindPlatformCredentials(t.Context(), platform, master)
		require.NoError(t, err)
		require.NotNil(t, loaded)
		require.Equal(t, doc.Lookup("_id").ObjectID(), loaded.Id)
		require.Equal(t, rev, loaded.Revision)
		require.Equal(t, wantKey, loaded.Key)
		require.Equal(t, wantSecret, loaded.Secret)
		require.True(t, bytes.Equal(doc, raw(t, platform)), "reading changed the encrypted record")
	}
	create := func(t *testing.T, platform, second string) (string, string) {
		t.Helper()
		change := APIConfig{Platform: platform, Key: key, Secret: second, Revision: revision(), Status: StatusEnable}
		require.NoError(t, store.SavePlatformCredentials(t.Context(), master, "", "", change))
		check(t, platform, change.Revision, key, second)
		return raw(t, platform).Lookup("_id").ObjectID().Hex(), change.Revision
	}

	t.Run("missing storage key never creates plaintext", func(t *testing.T) {
		change := APIConfig{Platform: "offline-no-key", Revision: revision(), Key: key, Status: StatusEnable}
		for _, root := range []string{"", " \t "} {
			err := store.SavePlatformCredentials(t.Context(), root, "", "", change)
			require.ErrorIs(t, err, ErrPlatformCredentialsUnavailable)
		}
		n, err := coll.CountDocuments(t.Context(), bson.M{"platform": change.Platform})
		require.NoError(t, err)
		require.Zero(t, n)
	})

	t.Run("ordinary raw writes cannot persist plaintext", func(t *testing.T) {
		const platform = "offline-plain"
		doc := APIConfig{Platform: platform, Key: key, Secret: secret, Status: StatusDisable}
		ctx := t.Context()
		require.ErrorIs(t, store.Insert(ctx, &doc), ErrPlatformCredentialsUnavailable)
		require.ErrorIs(t, store.InsertPlatform(ctx, &doc), ErrPlatformCredentialsUnavailable)
		id, rev := create(t, platform, secret)
		before := raw(t, platform)
		require.ErrorIs(t, store.Update(ctx, id, platform, bson.M{"key": key}), ErrPlatformCredentialsUnavailable)
		require.ErrorIs(t, store.UpdatePlatform(ctx, id, platform, rev, bson.M{"secret": secret}), ErrPlatformCredentialsUnavailable)
		require.True(t, bytes.Equal(before, raw(t, platform)))
	})

	t.Run("legacy reads do not migrate and edits preserve the other field", func(t *testing.T) {
		const platform = "offline-legacy"
		id := primitive.NewObjectID()
		_, err := coll.InsertOne(t.Context(), bson.M{
			"_id": id, "platform": platform, "key": key, "secret": secret, "status": StatusEnable,
		})
		require.NoError(t, err)
		before := raw(t, platform)
		loaded, err := store.FindPlatformCredentials(t.Context(), platform, master)
		require.NoError(t, err)
		require.NotNil(t, loaded)
		require.Equal(t, key, loaded.Key)
		require.Equal(t, secret, loaded.Secret)
		require.True(t, bytes.Equal(before, raw(t, platform)))

		migrate := APIConfig{Platform: platform, Revision: revision(), Version: "edited"}
		err = store.SavePlatformCredentials(t.Context(), "", id.Hex(), InitialAPIConfigRevision, migrate)
		require.ErrorIs(t, err, ErrPlatformCredentialsUnavailable)
		require.True(t, bytes.Equal(before, raw(t, platform)))
		save := func(expected string, change APIConfig) error {
			return store.SavePlatformCredentials(t.Context(), master, id.Hex(), expected, change)
		}
		require.NoError(t, save(InitialAPIConfigRevision, migrate))
		check(t, platform, migrate.Revision, key, secret)
		require.Equal(t, id, raw(t, platform).Lookup("_id").ObjectID())
		first := APIConfig{Platform: platform, Revision: revision(), Key: "replacement-first"}
		require.NoError(t, save(migrate.Revision, first))
		check(t, platform, first.Revision, first.Key, secret)
		second := APIConfig{Platform: platform, Revision: revision(), Secret: "replacement-second"}
		before = raw(t, platform)
		require.ErrorIs(t, save(InitialAPIConfigRevision, second), ErrAPIConfigConflict)
		require.ErrorIs(t, save(migrate.Revision, second), ErrAPIConfigConflict)
		require.True(t, bytes.Equal(before, raw(t, platform)))
		require.NoError(t, save(first.Revision, second))
		check(t, platform, second.Revision, first.Key, second.Secret)
	})

	reject := func(t *testing.T, platform, root string) {
		t.Helper()
		before := raw(t, platform)
		got, err := store.FindPlatformCredentials(t.Context(), platform, root)
		require.ErrorIs(t, err, ErrPlatformCredentialsUnavailable)
		require.Nil(t, got)
		require.True(t, bytes.Equal(before, raw(t, platform)))
		id, rev := before.Lookup("_id").ObjectID().Hex(), before.Lookup("revision").StringValue()
		change := APIConfig{Platform: platform, Revision: revision(), Key: "new-first", Secret: "new-second"}
		err = store.SavePlatformCredentials(t.Context(), root, id, rev, change)
		require.ErrorIs(t, err, ErrPlatformCredentialsUnavailable)
		require.True(t, bytes.Equal(before, raw(t, platform)), "failed replacement changed the record")
	}
	t.Run("ciphertext belongs to one platform and one record", func(t *testing.T) {
		const original, renamed = "offline-original", "offline-renamed"
		create(t, original, secret)
		var copyDoc bson.M
		require.NoError(t, bson.Unmarshal(raw(t, original), &copyDoc))
		// Keep the ID and change only the platform.
		_, err := coll.UpdateOne(t.Context(), bson.M{"_id": copyDoc["_id"]}, bson.M{"$set": bson.M{"platform": renamed}})
		require.NoError(t, err)
		reject(t, renamed, master)
		// Keep the original platform and change only the ID.
		copyDoc["_id"] = primitive.NewObjectID()
		_, err = coll.InsertOne(t.Context(), copyDoc)
		require.NoError(t, err)
		reject(t, original, master)
	})

	for _, tc := range []struct {
		platform string
		root     string
		damage   bson.M
	}{
		{"offline-missing", "", nil},
		{"offline-wrong", "unrelated-fixture-root", nil},
		{"offline-mixed-key", master, bson.M{"key": "ambiguous-first"}},
		{"offline-mixed-secret", master, bson.M{"secret": "ambiguous-second"}},
		{"offline-truncated", master, bson.M{"sealed_credentials.data": []byte{1, 2}}},
		{"offline-presence", master, bson.M{"sealed_credentials.has_secret": false}},
		{"offline-version", master, bson.M{"sealed_credentials.version": 999}},
		{"offline-field-type", master, bson.M{"sealed_credentials.data": bson.M{"invalid": true}}},
		{"offline-object-type", master, bson.M{"sealed_credentials": "invalid"}},
		{"offline-null", master, bson.M{"sealed_credentials": nil}},
		{"offline-malformed", master, bson.M{"sealed_credentials": bson.M{}}},
	} {
		t.Run(tc.platform, func(t *testing.T) {
			id, rev := create(t, tc.platform, secret)
			if tc.damage != nil {
				_, err := coll.UpdateOne(t.Context(), bson.M{"platform": tc.platform}, bson.M{"$set": tc.damage})
				require.NoError(t, err)
			}
			rows, err := store.FindAll(t.Context())
			require.NoError(t, err)
			require.NotEmpty(t, rows)
			reject(t, tc.platform, tc.root)
			before := raw(t, tc.platform)
			stop := APIConfig{Platform: tc.platform, Revision: revision(), Status: StatusDisable}
			combined := stop
			combined.Version = "other"
			err = store.SavePlatformCredentials(t.Context(), tc.root, id, rev, combined)
			require.ErrorIs(t, err, ErrPlatformCredentialsUnavailable)
			require.True(t, bytes.Equal(before, raw(t, tc.platform)))
			require.NoError(t, store.SavePlatformCredentials(t.Context(), tc.root, id, rev, stop))
			after := raw(t, tc.platform)
			require.Equal(t, StatusDisable, after.Lookup("status").StringValue())
			require.Equal(t, stop.Revision, after.Lookup("revision").StringValue())
			for _, field := range []string{"key", "secret", "sealed_credentials"} {
				require.True(t, before.Lookup(field).Equal(after.Lookup(field)), "disable changed %s", field)
			}
			got, err := store.FindPlatformCredentials(t.Context(), tc.platform, tc.root)
			require.NoError(t, err)
			require.Nil(t, got)
			enable := APIConfig{Platform: tc.platform, Revision: revision(), Status: StatusEnable}
			err = store.SavePlatformCredentials(t.Context(), tc.root, id, stop.Revision, enable)
			require.ErrorIs(t, err, ErrPlatformCredentialsUnavailable)
			require.True(t, bytes.Equal(after, raw(t, tc.platform)))
		})
	}

	t.Run("concurrent edits commit exactly one complete revision", func(t *testing.T) {
		const platform = "offline-concurrent"
		id, rev := create(t, platform, "")
		ctx := t.Context()
		var changes [8]APIConfig
		var results [len(changes)]error
		start := make(chan struct{})
		var ready, done sync.WaitGroup
		ready.Add(len(changes))
		for i := range changes {
			changes[i] = APIConfig{Platform: platform, Revision: revision(), Key: revision(), Secret: revision()}
			done.Go(func() {
				ready.Done()
				<-start
				results[i] = store.SavePlatformCredentials(ctx, master, id, rev, changes[i])
			})
		}
		ready.Wait()
		close(start)
		done.Wait()
		var winners []APIConfig
		for i, err := range results {
			if err == nil {
				winners = append(winners, changes[i])
			} else {
				require.ErrorIs(t, err, ErrAPIConfigConflict)
			}
		}
		require.Len(t, winners, 1)
		winner := winners[0]
		check(t, platform, winner.Revision, winner.Key, winner.Secret)
	})
}
