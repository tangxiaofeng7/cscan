package logic

import (
	"context"
	"sync"
	"testing"

	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestSystemConfigDefaultsAndReadFailures(t *testing.T) {
	s := accountFixture(t)
	ctx := t.Context()
	check := func(ctx context.Context, expected int) {
		t.Helper()
		r, err := NewRegistrationConfigGetLogic(ctx, s).Get()
		require.NoError(t, err)
		h, err := NewHighRiskFilterConfigGetLogic(ctx, s).HighRiskFilterConfigGet()
		require.NoError(t, err)
		b, err := NewBrandingConfigGetLogic(ctx, s).BrandingConfigGet()
		require.NoError(t, err)
		th, err := NewThemeConfigGetLogic(ctx, s).ThemeConfigGet()
		require.NoError(t, err)
		require.Equal(t, []int{expected, expected, expected, expected}, []int{r.Code, h.Code, b.Code, th.Code})
		if expected == 0 {
			require.False(t, r.Config.Enabled)
			require.True(t, r.Config.RequireApproval)
			require.Empty(t, r.Config.UpdateTime)
			require.False(t, h.Config.Enabled)
			require.Equal(t, "CSCAN", b.Config.Title)
			require.Equal(t, "system", th.Config.Theme)
		} else {
			require.Nil(t, r.Config)
			require.Nil(t, h.Config)
			require.Nil(t, b.Config)
			require.Nil(t, th.Config)
		}
	}
	t.Run("missing", func(t *testing.T) {
		r, err := NewRegistrationConfigGetLogic(ctx, s).Get()
		require.NoError(t, err)
		require.True(t, r.Config.RequireApproval)
		require.Empty(t, r.Config.UpdateTime)
	})
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	check(cancelled, 500)
	check(ctx, 0)
	for _, key := range []string{registrationConfigKey, brandingConfigKey, themeConfigKey, highRiskFilterConfigKey} {
		_, err := s.MongoDB.Collection("system_config").InsertOne(ctx, bson.M{"key": key, "config": nil})
		require.NoError(t, err)
	}
	check(ctx, 500)
}

func TestInvalidSetupMarkerStaysClosed(t *testing.T) {
	s := accountFixture(t)
	ctx := t.Context()
	coll := s.MongoDB.Collection("system_config")
	for _, value := range []any{nil, "true", 1} {
		_, err := coll.InsertOne(ctx, bson.M{"key": firstDeployCompletedKey, "value": value})
		require.NoError(t, err)
		got, err := NewSystemStatusLogic(ctx, s).Check()
		require.NoError(t, err)
		require.Equal(t, 500, got.Code)
		require.False(t, got.IsFirstDeploy)
		require.False(t, got.RegisterEnabled)
		resp, err := NewUserRegisterLogic(ctx, s).Register(&types.RegisterReq{Username: "blocked", Password: "Example123"})
		require.Error(t, err)
		require.Nil(t, resp)
		_, err = coll.DeleteOne(ctx, bson.M{"key": firstDeployCompletedKey})
		require.NoError(t, err)
	}
}

func TestSetupRecordIdentityMongo(t *testing.T) {
	const key = firstDeployCompletedKey
	const reserved = "system_config:" + key
	for _, tc := range []struct {
		name string
		row  bson.M
	}{
		{"missing key", bson.M{"_id": reserved, "value": true}},
		{"misnamed key", bson.M{"_id": reserved, "Key": key, "value": true}},
		{"different key", bson.M{"_id": reserved, "key": "other", "value": true}},
		{"other settings identity", bson.M{"_id": "system_config:" + themeConfigKey, "key": key, "value": false}},
		{"ambiguous flag", bson.M{"key": key, "value": false, "Value": true}},
		{"ambiguous key", bson.M{"key": key, "KEY": "other", "value": false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := accountFixture(t)
			ctx := t.Context()
			coll := s.MongoDB.Collection("system_config")
			_, err := coll.InsertOne(ctx, tc.row)
			require.NoError(t, err)
			before := notificationSettingsSnapshot(t, coll)
			view, err := NewSystemStatusLogic(ctx, s).Check()
			require.NoError(t, err)
			require.Equal(t, 500, view.Code)
			require.False(t, view.IsFirstDeploy || view.RegisterEnabled)
			resp, err := NewUserRegisterLogic(ctx, s).Register(&types.RegisterReq{Username: "fixture", Password: "Fixture1234"})
			require.Error(t, err)
			require.Nil(t, resp)
			count, err := s.MongoDB.Collection("user").CountDocuments(ctx, bson.M{})
			require.NoError(t, err)
			require.Zero(t, count)
			require.Equal(t, before, notificationSettingsSnapshot(t, coll))
		})
	}
}

func TestSetupMarkerWriteIdentityMongo(t *testing.T) {
	const key = firstDeployCompletedKey
	for _, tc := range []struct {
		name string
		next bson.M
	}{
		{"unchanged", nil},
		{"replaced", bson.M{"_id": "replacement", "key": key, "value": false}},
		{"array key", bson.M{"_id": "legacy", "key": bson.A{key, "other"}, "value": false}},
		{"array flag", bson.M{"_id": "legacy", "key": key, "value": bson.A{false}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := accountFixture(t)
			ctx := t.Context()
			coll := s.MongoDB.Collection("system_config")
			_, err := coll.InsertOne(ctx, bson.M{"_id": "legacy", "key": key, "value": false, "note": "keep"})
			require.NoError(t, err)
			policy, err := registrationPolicy(ctx, s)
			require.NoError(t, err)
			require.True(t, policy.first)
			if tc.next != nil {
				_, err = coll.DeleteOne(ctx, bson.M{"_id": "legacy"})
				require.NoError(t, err)
				_, err = coll.InsertOne(ctx, tc.next)
				require.NoError(t, err)
			}
			before := notificationSettingsSnapshot(t, coll)
			policy.markDeploymentCompleted(ctx, s.MongoDB)
			after := notificationSettingsSnapshot(t, coll)
			require.Len(t, after, 1)
			if tc.next != nil {
				require.Equal(t, before, after)
				return
			}
			require.Equal(t, "legacy", after[0].Lookup("_id").StringValue())
			require.Equal(t, "keep", after[0].Lookup("note").StringValue())
			require.True(t, after[0].Lookup("value").Boolean())
		})
	}
}

func TestThemeConfigRejectsInvalidNames(t *testing.T) {
	s := accountFixture(t)
	ctx := t.Context()
	save := NewThemeConfigSaveLogic(ctx, s)
	collection := s.MongoDB.Collection("system_config")
	inserted, err := collection.InsertOne(ctx, bson.M{"key": themeConfigKey, "config": bson.M{"theme": "system"}})
	require.NoError(t, err)
	res, err := save.ThemeConfigSave(&types.ThemeConfigSaveReq{Theme: "dark", ThemeStyle: "console"})
	require.NoError(t, err)
	require.Zero(t, res.Code)
	for _, req := range []types.ThemeConfigSaveReq{
		{Theme: "", ThemeStyle: "console"},
		{Theme: "custom", ThemeStyle: "console"},
		{Theme: "system", ThemeStyle: "bad style"},
	} {
		res, err := save.ThemeConfigSave(&req)
		require.NoError(t, err)
		require.Equal(t, 400, res.Code)
	}
	require.NoError(t, collection.FindOne(ctx, bson.M{"_id": inserted.InsertedID, "config.theme": "dark"}).Err())
	got, err := NewThemeConfigGetLogic(ctx, s).ThemeConfigGet()
	require.NoError(t, err)
	require.Equal(t, "console", got.Config.ThemeStyle)
}

func TestConcurrentSystemConfigSave(t *testing.T) {
	s := accountFixture(t)
	ctx := t.Context()
	start := make(chan struct{})
	codes := make(chan int, 16)
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			<-start
			res, err := NewRegistrationConfigSaveLogic(ctx, s).Save(&types.RegistrationConfigSaveReq{
				Enabled: i%2 == 0, RequireApproval: true, Revision: settingAbsent,
			})
			if err != nil || res == nil {
				t.Errorf("save: %v %v", res, err)
				return
			}
			codes <- res.Code
		})
	}
	close(start)
	wg.Wait()
	close(codes)
	totals := make(map[int]int)
	for code := range codes {
		totals[code]++
	}
	require.Equal(t, map[int]int{0: 1, 409: 15}, totals)
	count, err := s.MongoDB.Collection("system_config").CountDocuments(ctx, bson.M{"key": registrationConfigKey})
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
	got, err := NewRegistrationConfigGetLogic(ctx, s).Get()
	require.NoError(t, err)
	require.Zero(t, got.Code)
	require.True(t, got.Config.RequireApproval)
	require.NotEmpty(t, got.Config.UpdateTime)
	require.NotEmpty(t, got.Revision)
	require.NotEqual(t, settingAbsent, got.Revision)
}
