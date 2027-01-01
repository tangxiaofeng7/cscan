package logic

import (
	"testing"

	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestManagedRecordEnvelope(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	revision := primitive.NewObjectID().Hex()
	record := func() bson.D {
		return bson.D{
			{Key: "_id", Value: primitive.NewObjectID()},
			{Key: "key", Value: registrationConfigKey},
			{Key: "config", Value: bson.M{"enabled": true, "requireApproval": false}},
			{Key: "revision", Value: revision},
		}
	}
	reject := func(name string, row bson.D, expected string) {
		mt.Run(name, func(mt *mtest.T) {
			s := registrationService(mt)
			// Mock the actual BSON, including duplicate keys that a map loses.
			reply := reportCursor("system_config", row)
			mt.AddMockResponses(reply, reply, reply, reply)
			got, err := NewRegistrationConfigGetLogic(mt.Context(), s).Get()
			require.NoError(mt, err)
			require.Equal(mt, 500, got.Code)
			require.Nil(mt, got.Config)
			require.Empty(mt, got.Revision)
			require.False(mt, got.Configured)
			require.NotContains(mt, got.Msg, "private-fixture")

			saved, err := NewRegistrationConfigSaveLogic(mt.Context(), s).Save(&types.RegistrationConfigSaveReq{
				Revision: expected, Enabled: false, RequireApproval: true,
			})
			require.NoError(mt, err)
			require.Equal(mt, 500, saved.Code)
			require.Nil(mt, saved.Config)
			require.Empty(mt, saved.Revision)
			require.NotContains(mt, saved.Msg, "private-fixture")
			require.Equal(mt, 500, setupCode(mt, s, false))
			require.Equal(mt, 500, setupCode(mt, s, true))
			require.Len(mt, mt.GetAllStartedEvents(), 4)
			require.Len(mt, setupCommands(mt, "find"), 4)
		})
	}
	for i, alias := range []string{"_ID", "Key", "Config", "Revision"} {
		row := record()
		key := row[i].Key
		reject("duplicate "+key, append(record(), bson.E{Key: key, Value: "private-fixture"}), revision)
		reject("extra "+alias, append(record(), bson.E{Key: alias, Value: "private-fixture"}), revision)
		row[i].Key = alias
		expected := revision
		if key == "revision" {
			expected = settingLegacy
		}
		reject("only "+alias, row, expected)
	}
	for _, tc := range []struct {
		name string
		id   any
	}{
		{"null id", nil},
		{"empty id", ""},
		{"zero id", primitive.NilObjectID},
	} {
		row := record()
		row[0].Value = tc.id
		reject(tc.name, row, revision)
	}
	row := record()
	row[3].Value = primitive.NilObjectID.Hex()
	reject("zero revision", row, primitive.NilObjectID.Hex())
}

func TestManagedRecordIdentityMongo(t *testing.T) {
	for _, tc := range []struct {
		key, other, field string
		config            bson.M
		update            any
	}{
		{brandingConfigKey, registrationConfigKey, "logoData",
			bson.M{"title": "Team", "logoData": "https://display.invalid/logo.png", "updateTime": "old"},
			types.BrandingConfig{Title: "Console", UpdateTime: "new"}},
		{registrationConfigKey, highRiskFilterConfigKey, "requireApproval",
			bson.M{"enabled": true, "requireApproval": false, "updateTime": "old"},
			types.RegistrationConfig{RequireApproval: true, UpdateTime: "new"}},
		{highRiskFilterConfigKey, brandingConfigKey, "high_risk_ports",
			legacyNotificationSetting(),
			types.HighRiskFilterConfig{HighRiskPorts: []int{80}, UpdateTime: "new"}},
	} {
		reserved := "system_config:" + tc.key
		record := func(id, key string) bson.M {
			return bson.M{"_id": id, "key": key, "config": tc.config}
		}
		for _, bad := range []struct {
			name string
			rows []any
		}{
			{"missing key", []any{bson.M{"_id": reserved, "config": tc.config}}},
			{"key alias", []any{bson.M{"_id": reserved, "Key": tc.key, "config": tc.config}}},
			{"wrong key", []any{record(reserved, tc.other)}},
			{"foreign identity", []any{record("system_config:"+tc.other, tc.key)}},
			{"collision with legacy", []any{record("settings", tc.key), record(reserved, tc.other)}},
		} {
			t.Run(tc.key+"/"+bad.name, func(t *testing.T) {
				s := newTestSvcCtxDB(t)
				ctx := t.Context()
				coll := s.MongoDB.Collection("system_config")
				_, err := coll.InsertMany(ctx, bad.rows)
				require.NoError(t, err)
				before := notificationSettingsSnapshot(t, coll)
				_, err = loadManagedSetting(ctx, s, tc.key)
				require.Error(t, err)
				for _, expected := range []string{settingAbsent, settingLegacy} {
					revision, code := saveManagedSetting(ctx, s, tc.key, expected, tc.update)
					require.Equal(t, 500, code)
					require.Empty(t, revision)
					require.Equal(t, before, notificationSettingsSnapshot(t, coll))
				}
			})
		}
		t.Run(tc.key+"/historical string identity", func(t *testing.T) {
			s := newTestSvcCtxDB(t)
			ctx := t.Context()
			coll := s.MongoDB.Collection("system_config")
			tc.config["extension"] = bson.M{"note": "keep"}
			row := record("settings", tc.key)
			row["note"] = "retain"
			_, err := coll.InsertOne(ctx, row)
			require.NoError(t, err)
			before := notificationSettingsSnapshot(t, coll)
			require.Len(t, before, 1)
			previous, err := loadManagedSetting(ctx, s, tc.key)
			require.NoError(t, err)
			require.Equal(t, settingLegacy, previous.revision)
			require.Equal(t, before, notificationSettingsSnapshot(t, coll))

			revision, code := saveManagedSetting(ctx, s, tc.key, previous.revision, tc.update)
			require.Zero(t, code)
			require.NotEmpty(t, revision)
			current, err := loadManagedSetting(ctx, s, tc.key)
			require.NoError(t, err)
			require.Equal(t, revision, current.revision)
			after := notificationSettingsSnapshot(t, coll)
			require.Len(t, after, 1)
			for _, path := range [][]string{{"_id"}, {"key"}, {"note"}, {"config", "extension"}} {
				require.Equal(t, before[0].Lookup(path...), after[0].Lookup(path...))
			}
			changed := after[0].Lookup("config", tc.field)
			require.NotZero(t, changed.Type)
			require.NotEqual(t, before[0].Lookup("config", tc.field), changed)
		})
	}
}
