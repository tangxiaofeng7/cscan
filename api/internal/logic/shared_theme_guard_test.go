package logic

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"cscan/api/internal/types"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func checkThemeRefusal(t *testing.T, resp *types.ThemeConfigResp, code int) {
	t.Helper()
	require.NotNil(t, resp)
	raw, err := json.Marshal(resp)
	require.NoError(t, err)
	assert.Equal(t, code, resp.Code)
	assert.True(t, resp.Config == nil, "refusal returned a public configuration")
	assert.False(t, bytes.Contains(raw, []byte("private-fixture")), "public response exposed private metadata")
}

func refuseStoredTheme(t *testing.T, rows ...any) {
	t.Helper()
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	coll := s.MongoDB.Collection("system_config")
	_, err := coll.InsertMany(ctx, rows)
	require.NoError(t, err)
	before := notificationSettingsSnapshot(t, coll)
	check := func(resp *types.ThemeConfigResp, err error) {
		t.Helper()
		require.NoError(t, err)
		checkThemeRefusal(t, resp, 500)
		assert.True(t, reflect.DeepEqual(before, notificationSettingsSnapshot(t, coll)), "refusal changed storage")
	}
	check(NewThemeConfigGetLogic(ctx, s).ThemeConfigGet())
	check(NewThemeConfigSaveLogic(ctx, s).ThemeConfigSave(&types.ThemeConfigSaveReq{Theme: "light", ThemeStyle: "classic"}))
}

func TestSharedThemeStorageMongo(t *testing.T) {
	row := func(config any) bson.M {
		return bson.M{"key": themeConfigKey, "config": config}
	}
	valid := bson.M{"theme": "dark", "themestyle": "classic"}
	for _, tc := range []struct {
		name string
		rows []any
	}{
		{"duplicate records", []any{row(valid), row(bson.M{"theme": "system"})}},
		{"array key", []any{bson.M{"key": bson.A{themeConfigKey, registrationConfigKey}, "config": valid}}},
		{"missing config", []any{bson.M{"key": themeConfigKey}}},
		{"null config", []any{row(nil)}},
		{"non document", []any{row("private-fixture")}},
		{"missing theme", []any{row(bson.M{"themestyle": "console"})}},
		{"invalid theme", []any{row(bson.M{"theme": "unknown"})}},
		{"binary theme", []any{row(bson.M{"theme": []byte("dark")})}},
		{"null theme", []any{row(bson.M{"theme": nil})}},
		{"null style", []any{row(bson.M{"theme": "dark", "themestyle": nil})}},
		{"binary style", []any{row(bson.M{"theme": "dark", "themeStyle": []byte("classic")})}},
		{"ambiguous style", []any{row(bson.M{"theme": "dark", "themeStyle": "classic", "themestyle": "console"})}},
		{"invalid palette", []any{row(bson.M{"theme": "dark", "themestyle": "fantastic:[]"})}},
		{"null time", []any{row(bson.M{"theme": "dark", "updateTime": nil})}},
		{"binary time", []any{row(bson.M{"theme": "dark", "updatetime": []byte("private-fixture")})}},
		{"private time", []any{row(bson.M{"theme": "dark", "updateTime": "token=private-fixture"})}},
	} {
		t.Run(tc.name, func(t *testing.T) { refuseStoredTheme(t, tc.rows...) })
	}

	for _, legacy := range []bool{true, false} {
		config := bson.M{"theme": "dark"}
		want := &types.ThemeConfig{Theme: "dark"}
		name := "theme only"
		if !legacy {
			name = "mixed case and extensions"
			want.ThemeStyle, want.UpdateTime = "console", "2020-01-01 00:00:00"
			config["themeStyle"], config["updateTime"] = want.ThemeStyle, want.UpdateTime
			config["extension"] = bson.M{"note": "private-fixture"}
		}
		t.Run(name, func(t *testing.T) {
			s := newTestSvcCtxDB(t)
			ctx := t.Context()
			coll := s.MongoDB.Collection("system_config")
			record := row(config)
			record["note"] = "retain"
			_, err := coll.InsertOne(ctx, record)
			require.NoError(t, err)
			before := notificationSettingsSnapshot(t, coll)
			require.Len(t, before, 1)
			read := func() *types.ThemeConfig {
				t.Helper()
				res, err := NewThemeConfigGetLogic(ctx, s).ThemeConfigGet()
				require.NoError(t, err)
				require.Zero(t, res.Code)
				require.NotNil(t, res.Config)
				return res.Config
			}
			require.Equal(t, want, read())
			require.Equal(t, before, notificationSettingsSnapshot(t, coll))
			for _, style := range []string{"classic", `fantastic:{"dark":{"color":"indigo"},"sync":false,"radius":0.75}`} {
				req := &types.ThemeConfigSaveReq{Theme: "light", ThemeStyle: style}
				res, err := NewThemeConfigSaveLogic(ctx, s).ThemeConfigSave(req)
				require.NoError(t, err)
				require.Zero(t, res.Code)
				require.NotNil(t, res.Config)
				require.Equal(t, req.Theme, res.Config.Theme)
				require.Equal(t, style, res.Config.ThemeStyle)
				require.NotEmpty(t, res.Config.UpdateTime)
				require.Equal(t, res.Config, read())
				after := notificationSettingsSnapshot(t, coll)
				require.Len(t, after, 1)
				require.Equal(t, before[0].Lookup("_id"), after[0].Lookup("_id"))
				require.Equal(t, before[0].Lookup("note"), after[0].Lookup("note"))
				if !legacy {
					require.Equal(t, before[0].Lookup("config", "extension"), after[0].Lookup("config", "extension"))
					require.Equal(t, style, after[0].Lookup("config", "themeStyle").StringValue())
					require.Equal(t, res.Config.UpdateTime, after[0].Lookup("config", "updateTime").StringValue())
				}
			}
		})
	}
}

func TestSharedThemePrivacyMongo(t *testing.T) {
	for _, tc := range []struct{ name, palette string }{
		{"private field", `{"light":{"apiKey":"private-fixture"}}`},
		{"private value", `{"dark":{"color":"cscan_pat_private-fixture"}}`},
		{"private nested item", `{"future":["blue","token=private-fixture"]}`},
		{"duplicate sync flag", `{"sync":true,"sync":false}`},
		{"duplicate nested alias", `{"dark":{"color":"blue","\u0063olor":"green"}}`},
	} {
		style := "fantastic:" + tc.palette
		t.Run("historical/"+tc.name, func(t *testing.T) {
			refuseStoredTheme(t, bson.M{"key": themeConfigKey, "config": bson.M{"theme": "system", "themestyle": style}})
		})
		for _, action := range []string{"create", "update"} {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				s := newTestSvcCtxDB(t)
				ctx := t.Context()
				coll := s.MongoDB.Collection("system_config")
				save := NewThemeConfigSaveLogic(ctx, s)
				if action == "update" {
					res, err := save.ThemeConfigSave(&types.ThemeConfigSaveReq{Theme: "system", ThemeStyle: "classic"})
					require.NoError(t, err)
					require.Zero(t, res.Code)
				}
				before := notificationSettingsSnapshot(t, coll)
				res, err := save.ThemeConfigSave(&types.ThemeConfigSaveReq{Theme: "dark", ThemeStyle: style})
				require.NoError(t, err)
				checkThemeRefusal(t, res, 400)
				assert.True(t, reflect.DeepEqual(before, notificationSettingsSnapshot(t, coll)), "rejected palette changed storage")
			})
		}
	}
}
