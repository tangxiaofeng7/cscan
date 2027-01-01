package model

import (
	"bytes"
	"testing"
	"time"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

func TestNotifyEditGuardMongo(t *testing.T) {
	store := NewNotifyConfigStore(testdb.Open(t), "fixture-notice-root")
	ctx := t.Context()
	const marker = "fixture-notice-password"
	for _, op := range []string{"save", "delete"} {
		for _, field := range []string{"name", "provider", "revision", "update_time", "create_time", "status", "web_url", "message_template", "sealed_config", "config", "high_risk_filter"} {
			t.Run(op+"/"+field, func(t *testing.T) {
				doc := &NotifyConfig{
					Provider: "smtp", Name: "$name", Status: StatusDisable, MessageTemplate: "$message",
					Config: `{"password":"` + marker + `"}`, WebURL: "https://console.invalid",
				}
				require.NoError(t, store.Insert(ctx, doc))
				stale, err := store.FindById(ctx, doc.Id.Hex())
				require.NoError(t, err)
				require.False(t, stale.CredentialsUnavailable)
				filter, err := bson.Marshal(stale.editFilter())
				require.NoError(t, err)
				require.False(t, bytes.Contains(filter, []byte(marker)))
				changed := bson.M{
					"name": "recreated", "provider": bson.A{doc.Provider}, "revision": bson.A{doc.Revision, "other"},
					"update_time": bson.A{doc.UpdateTime}, "create_time": doc.CreateTime.Add(time.Second),
					"status": StatusEnable, "message_template": "edited", "web_url": "https://different.invalid",
					"sealed_config": []byte("changed"), "config": bson.A{notifyConfigMarker},
					"high_risk_filter": bson.M{"enabled": true},
				}
				_, err = store.coll.UpdateByID(ctx, doc.Id, bson.M{"$set": bson.M{field: changed[field]}})
				require.NoError(t, err)
				read := func() bson.Raw {
					t.Helper()
					raw, err := store.coll.FindOne(ctx, bson.M{"_id": doc.Id}).Raw()
					require.NoError(t, err)
					return raw
				}
				before := read()
				if op == "save" {
					err = store.UpdateChannel(ctx, stale, bson.M{"name": "stale"})
				} else {
					err = store.Delete(ctx, stale)
				}
				require.ErrorIs(t, err, mongo.ErrNoDocuments)
				require.True(t, bytes.Equal(before, read()))
			})
		}
	}
	t.Run("private metadata stays out of predicates", func(t *testing.T) {
		const private = "cscan_pat_" + marker
		doc := &NotifyConfig{
			Provider: private, Name: private, MessageTemplate: "Bearer " + marker,
			Config: "{}", WebURL: "https://user:" + marker + "@display.invalid",
			HighRiskFilter: &HighRiskFilter{HighRiskFingerprints: []string{private}},
		}
		require.NoError(t, store.Insert(ctx, doc))
		row, err := store.FindById(ctx, doc.Id.Hex())
		require.NoError(t, err)
		filter, err := bson.Marshal(row.editFilter())
		require.NoError(t, err)
		require.False(t, bytes.Contains(filter, []byte(marker)))
		require.NoError(t, store.UpdateChannel(ctx, row, bson.M{"status": StatusDisable}))
	})
	t.Run("legacy fields", func(t *testing.T) {
		id := primitive.NewObjectID()
		_, err := store.coll.InsertOne(ctx, bson.M{"_id": id, "provider": "smtp", "config": `{"password":"` + marker + `"}`})
		require.NoError(t, err)
		legacy, err := store.FindById(ctx, id.Hex())
		require.NoError(t, err)
		filter, err := bson.Marshal(legacy.editFilter())
		require.NoError(t, err)
		require.False(t, bytes.Contains(filter, []byte(marker)))
		require.NoError(t, store.UpdateChannel(ctx, legacy, bson.M{"name": "$name", "message_template": "$message"}))
		current, err := store.FindById(ctx, id.Hex())
		require.NoError(t, err)
		require.True(t, current.protected && current.Config == legacy.Config)
		require.NoError(t, store.Delete(ctx, current))
	})
}

func TestNotifyLegacyEditGuardMongo(t *testing.T) {
	store := NewNotifyConfigStore(testdb.Open(t), "fixture-notice-root")
	ctx := t.Context()
	for _, op := range []string{"edit", "disable", "delete"} {
		for _, field := range []string{"config", "name", "revision", "high_risk_filter", "message_template"} {
			t.Run(op+"/"+field, func(t *testing.T) {
				id := primitive.NewObjectID()
				private := "cscan_pat_private-fixture"
				record := bson.M{
					"_id": id, "provider": "smtp", "status": StatusEnable,
					"name": private, "message_template": private, "revision": private,
					"config":           `{"password":"private-fixture"}`,
					"high_risk_filter": bson.M{"high_risk_fingerprints": bson.A{private}},
				}
				_, err := store.coll.InsertOne(ctx, record)
				require.NoError(t, err)
				stale, err := store.FindById(ctx, id.Hex())
				require.NoError(t, err)
				filter, err := bson.Marshal(stale.editFilter())
				require.NoError(t, err)
				require.False(t, bytes.Contains(filter, []byte("private-fixture")))
				var changed any = private + "-new"
				switch field {
				case "high_risk_filter":
					changed = bson.M{"high_risk_fingerprints": bson.A{private + "-new"}}
				case "config":
					changed = `{"password":"changed-fixture"}`
				}
				_, err = store.coll.UpdateByID(ctx, id, bson.M{"$set": bson.M{field: changed}})
				require.NoError(t, err)
				read := func() bson.Raw {
					t.Helper()
					row, err := store.coll.FindOne(ctx, bson.M{"_id": id}).Raw()
					require.NoError(t, err)
					return row
				}
				before := read()
				switch op {
				case "edit":
					err = store.UpdateChannel(ctx, stale, bson.M{"name": "renamed"})
				case "disable":
					err = store.UpdateChannel(ctx, stale, bson.M{"status": StatusDisable})
				case "delete":
					err = store.Delete(ctx, stale)
				}
				require.ErrorIs(t, err, mongo.ErrNoDocuments)
				require.True(t, bytes.Equal(before, read()))
			})
		}
	}
	t.Run("unmarked revision", func(t *testing.T) {
		id := primitive.NewObjectID()
		_, err := store.coll.InsertOne(ctx, bson.M{
			"_id": id, "provider": "smtp", "revision": "private-fixture", "config": "{}",
		})
		require.NoError(t, err)
		row, err := store.FindById(ctx, id.Hex())
		require.NoError(t, err)
		filter, err := bson.Marshal(row.editFilter())
		require.NoError(t, err)
		require.False(t, bytes.Contains(filter, []byte("private-fixture")))
	})
	t.Run("freshly inserted", func(t *testing.T) {
		first := &NotifyConfig{Provider: "mock", Config: "{}"}
		require.NoError(t, store.Insert(ctx, first))
		require.NoError(t, store.UpdateChannel(ctx, first, bson.M{"name": "renamed"}))
		second := &NotifyConfig{Provider: "mock2", Config: "{}"}
		require.NoError(t, store.CreateChannel(ctx, second))
		require.NoError(t, store.Delete(ctx, second))
	})
}
