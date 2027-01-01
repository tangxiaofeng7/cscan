package logic

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/logprivacy"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func legacyNotificationSetting() bson.M {
	return bson.M{
		"enabled":                  true,
		"high_risk_fingerprints":   bson.A{"示例"},
		"high_risk_ports":          bson.A{int32(443), int64(8443)},
		"high_risk_poc_severities": bson.A{"high"},
		"new_asset_notify":         false,
		"extension":                bson.M{"note": "preserve"},
	}
}

// Include the entire collection so an unintended insert is observable too.
func notificationSettingsSnapshot(t *testing.T, coll *mongo.Collection) []bson.Raw {
	t.Helper()
	cursor, err := coll.Find(t.Context(), bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
	require.NoError(t, err)
	var rows []bson.Raw
	require.NoError(t, cursor.All(t.Context(), &rows))
	return rows
}

func checkNotificationRefusal(t *testing.T, resp *types.HighRiskFilterConfigResp, code int) {
	t.Helper()
	require.NotNil(t, resp)
	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.Equal(t, code, resp.Code)
	assert.True(t, resp.Config == nil && resp.Revision == "", "refusal returned settings or a revision")
	assert.False(t, bytes.Contains(raw, []byte("private-fixture")), "refusal exposed private metadata")
}

func TestNotificationFilterPrivacyMongo(t *testing.T) {
	for _, action := range []string{"create", "update"} {
		for _, tc := range []struct {
			name, fingerprint, severity string
		}{
			{"credential in fingerprint", "apiKey=private-fixture", ""},
			{"platform token", "team cscan_pat_private-fixture", ""},
			{"encoded assignment", "", "token%3Dprivate-fixture"},
			{"control character", "", "high\nprivate-fixture"},
			{"masked selection", " **** ", ""},
			{"redacted selection", "", logprivacy.Omitted},
		} {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				s := newTestSvcCtxDB(t)
				coll := s.MongoDB.Collection("system_config")
				save := NewHighRiskFilterConfigSaveLogic(t.Context(), s)
				input := types.HighRiskFilterConfigSaveReq{
					Revision: settingAbsent, Enabled: true, FixedNotify: new(false),
					HighRiskFingerprints: []string{"示例"}, HighRiskPocSeverities: []string{"高危"},
				}
				if action == "update" {
					saved, err := save.HighRiskFilterConfigSave(&input)
					require.NoError(t, err)
					require.Zero(t, saved.Code)
					require.NotEmpty(t, saved.Revision)
					input.Revision = saved.Revision
				}
				// An ordinary first label must not hide a private later item.
				if tc.fingerprint != "" {
					input.HighRiskFingerprints = append(input.HighRiskFingerprints, tc.fingerprint)
				} else {
					input.HighRiskPocSeverities = append(input.HighRiskPocSeverities, tc.severity)
				}
				before := notificationSettingsSnapshot(t, coll)
				resp, err := save.HighRiskFilterConfigSave(&input)
				require.NoError(t, err)
				checkNotificationRefusal(t, resp, 400)
				assert.True(t, reflect.DeepEqual(before, notificationSettingsSnapshot(t, coll)), "rejected input changed storage")
			})
		}
	}
}

func TestNotificationSettingRefusesInvalidStorageMongo(t *testing.T) {
	const key = highRiskFilterConfigKey
	record := func(config any) bson.M {
		return bson.M{"key": key, "config": config}
	}
	with := func(field string, value any) bson.M {
		config := legacyNotificationSetting()
		config[field] = value
		return record(config)
	}
	for _, tc := range []struct {
		name string
		rows []any
	}{
		{"array key", []any{bson.M{"key": bson.A{key, themeConfigKey}, "config": legacyNotificationSetting()}}},
		{"duplicate records", []any{record(legacyNotificationSetting()), with("enabled", false)}},
		{"missing config", []any{bson.M{"key": key}}},
		{"null config", []any{record(nil)}},
		{"scalar config", []any{record("private-fixture")}},
		{"empty config", []any{record(bson.M{})}},
		{"numeric enabled", []any{with("enabled", int32(1))}},
		{"ambiguous enabled", []any{with("Enabled", false)}},
		{"numeric new asset flag", []any{with("new_asset_notify", int32(0))}},
		{"numeric optional flag", []any{with("new_risk_notify", int32(1))}},
		{"string optional flag", []any{with("fixed_notify", "false")}},
		{"invalid port type", []any{with("high_risk_ports", bson.A{true})}},
		{"invalid port range", []any{with("high_risk_ports", bson.A{65536})}},
		{"duplicate ports", []any{with("high_risk_ports", bson.A{int32(443), int64(443)})}},
		{"invalid fingerprint", []any{with("high_risk_fingerprints", bson.A{[]byte("private-fixture")})}},
		{"invalid severity", []any{with("high_risk_poc_severities", bson.A{nil})}},
		{"invalid time", []any{with("update_time", []byte("private-fixture"))}},
		{"private fingerprint", []any{with("high_risk_fingerprints", bson.A{"示例", "cscan_mcp_private-fixture"})}},
		{"private severity", []any{with("high_risk_poc_severities", bson.A{"high", "Bearer private-fixture"})}},
		{"private time", []any{with("update_time", "token=private-fixture")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newTestSvcCtxDB(t)
			ctx := t.Context()
			coll := s.MongoDB.Collection("system_config")
			_, err := coll.InsertMany(ctx, tc.rows)
			require.NoError(t, err)
			before := notificationSettingsSnapshot(t, coll)
			check := func(resp *types.HighRiskFilterConfigResp, err error) {
				t.Helper()
				require.NoError(t, err)
				checkNotificationRefusal(t, resp, 500)
				assert.True(t, reflect.DeepEqual(before, notificationSettingsSnapshot(t, coll)), "invalid storage was changed")
			}
			check(NewHighRiskFilterConfigGetLogic(ctx, s).HighRiskFilterConfigGet())
			check(NewHighRiskFilterConfigSaveLogic(ctx, s).HighRiskFilterConfigSave(
				&types.HighRiskFilterConfigSaveReq{HighRiskPorts: []int{80}},
			))
		})
	}
}

func TestNotificationSettingLegacyMetadataMongo(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	coll := s.MongoDB.Collection("system_config")
	result, err := coll.InsertOne(ctx, bson.M{
		"key": highRiskFilterConfigKey, "config": legacyNotificationSetting(), "note": "retain",
	})
	require.NoError(t, err)
	raw := func() bson.Raw {
		t.Helper()
		row, err := coll.FindOne(ctx, bson.M{"_id": result.InsertedID}).Raw()
		require.NoError(t, err)
		return row
	}
	before := raw()
	reader := NewHighRiskFilterConfigGetLogic(ctx, s)
	current, err := reader.HighRiskFilterConfigGet()
	require.NoError(t, err)
	require.Zero(t, current.Code)
	require.Equal(t, &types.HighRiskFilterConfig{
		Enabled: true, HighRiskPorts: []int{443, 8443},
		HighRiskFingerprints: []string{"示例"}, HighRiskPocSeverities: []string{"high"},
	}, current.Config)
	require.Equal(t, before, raw())

	saved, err := NewHighRiskFilterConfigSaveLogic(ctx, s).HighRiskFilterConfigSave(&types.HighRiskFilterConfigSaveReq{
		HighRiskPorts: []int{80}, NewAssetNotify: true, FixedNotify: new(false),
	})
	require.NoError(t, err)
	require.Zero(t, saved.Code)
	require.NotNil(t, saved.Config)
	require.Equal(t, new(false), saved.Config.FixedNotify)
	require.Nil(t, saved.Config.NewRiskNotify)
	require.NotEmpty(t, saved.Config.UpdateTime)
	current, err = reader.HighRiskFilterConfigGet()
	require.NoError(t, err)
	require.Zero(t, current.Code)
	require.Equal(t, saved.Config, current.Config)
	after := raw()
	require.Equal(t, before.Lookup("note"), after.Lookup("note"))
	require.Equal(t, before.Lookup("config", "extension"), after.Lookup("config", "extension"))
	count, err := coll.CountDocuments(ctx, bson.M{"key": highRiskFilterConfigKey})
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}
