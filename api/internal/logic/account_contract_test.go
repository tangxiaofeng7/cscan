package logic

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestUserListAuthorizationAndLiteralSearch(t *testing.T) {
	s := newTestSvcCtxDB(t)
	s.UserModel = model.NewUserModel(s.MongoDB)
	s.RoleModel = model.NewRoleModel(s.MongoDB)
	id := primitive.NewObjectID()
	_, err := s.MongoDB.Collection(model.UserCollection).InsertMany(t.Context(), []any{
		model.User{Id: id, Username: "A.B", Role: model.RoleUser, Password: "private-hash"},
		model.User{Username: "axb", Role: model.RoleUser},
	})
	require.NoError(t, err)
	req := types.UserListReq{Page: 1, PageSize: 10, Search: "a.b"}
	for _, role := range []string{"", model.RoleUser, "missing-role"} {
		ctx := context.WithValue(t.Context(), middleware.RoleKey, role)
		got, err := NewUserListLogic(ctx, s).UserList(&req)
		require.NoError(t, err)
		require.Equal(t, 403, got.Code)
		require.Empty(t, got.List)
	}
	ctx := context.WithValue(t.Context(), middleware.RoleKey, model.RoleAdmin)
	got, err := NewUserListLogic(ctx, s).UserList(&req)
	require.NoError(t, err)
	require.Zero(t, got.Code)
	require.Equal(t, 1, got.Total)
	require.Len(t, got.List, 1)
	require.Equal(t, id.Hex(), got.List[0].Id)
	body, err := json.Marshal(got)
	require.NoError(t, err)
	require.NotContains(t, string(body), "private-hash")

	created, err := NewUserCreateLogic(ctx, s).UserCreate(&types.UserCreateReq{
		Username: "new", Password: "TestOnly123!", Role: "missing-role",
	})
	require.NoError(t, err)
	require.Equal(t, 400, created.Code)
	updated, err := NewUserUpdateLogic(ctx, s).UserUpdate(&types.UserUpdateReq{
		Id: id.Hex(), Username: "A.B", Role: "missing-role",
	})
	require.NoError(t, err)
	require.Equal(t, 400, updated.Code)
	persisted, err := s.UserModel.FindById(ctx, id.Hex())
	require.NoError(t, err)
	require.Equal(t, model.RoleUser, persisted.Role)
	count, err := s.UserModel.Count(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
}

func TestRegistrationSwitchAfterFirstDeployment(t *testing.T) {
	s := newTestSvcCtxDB(t)
	s.UserModel = model.NewUserModel(s.MongoDB)
	ctx := t.Context()
	status := NewSystemStatusLogic(ctx, s)
	initial, err := status.Check()
	require.NoError(t, err)
	require.True(t, initial.IsFirstDeploy)
	require.True(t, initial.RegisterEnabled)
	_, err = s.MongoDB.Collection(model.UserCollection).InsertOne(ctx, model.User{Username: "owner"})
	require.NoError(t, err)
	revision := settingAbsent
	for _, enabled := range []bool{false, true, false} {
		save, err := NewRegistrationConfigSaveLogic(ctx, s).Save(&types.RegistrationConfigSaveReq{Enabled: enabled, Revision: revision})
		require.NoError(t, err)
		require.Zero(t, save.Code)
		require.NotEqual(t, revision, save.Revision)
		revision = save.Revision
		got, err := status.Check()
		require.NoError(t, err)
		require.Zero(t, got.Code)
		require.True(t, got.HasUsers)
		require.False(t, got.IsFirstDeploy)
		// The login page needs an explicit false even on the cached deployment path.
		body, err := json.Marshal(got)
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, json.Unmarshal(body, &payload))
		require.Equal(t, enabled, payload["registerEnabled"])
	}
}

func TestPersonalTokenOnlyDisclosedAtCreation(t *testing.T) {
	s := newTestSvcCtxDB(t)
	s.UserTokenModel = model.NewUserTokenModel(s.MongoDB)
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, primitive.NewObjectID().Hex())
	profile := NewUserProfileLogic(ctx, s)
	created, err := profile.UserTokenCreate(&types.UserTokenCreateReq{Name: "local"})
	require.NoError(t, err)
	require.Zero(t, created.Code)
	require.NotEmpty(t, created.Token)
	collection := s.UserTokenModel.Collection()
	var raw bson.Raw
	require.NoError(t, collection.FindOne(ctx, bson.M{}).Decode(&raw))
	require.False(t, bytes.Contains(raw, []byte(created.Token)), "stored token in plain text")
	require.False(t, raw.Lookup("plain_token").Type.IsValid())
	hash := model.HashPAT(created.Token)
	require.Equal(t, hash, raw.Lookup("token_hash").StringValue())
	_, err = collection.UpdateOne(ctx, bson.M{}, bson.M{"$set": bson.M{"plain_token": created.Token}})
	require.NoError(t, err)
	for _, expected := range []int64{1, 0} {
		modified, err := s.UserTokenModel.RemoveLegacyPlainTokens(ctx)
		require.NoError(t, err)
		require.Equal(t, expected, modified)
	}
	list, err := profile.UserTokenList()
	require.NoError(t, err)
	require.Zero(t, list.Code)
	require.Len(t, list.List, 1)
	require.Equal(t, created.Prefix, list.List[0].Prefix)
	body, err := json.Marshal(list)
	require.NoError(t, err)
	for _, secret := range []string{created.Token, hash} {
		require.False(t, bytes.Contains(body, []byte(secret)), "list exposed a token or hash")
	}
	other := context.WithValue(t.Context(), middleware.UserIdKey, primitive.NewObjectID().Hex())
	foreign, err := NewUserProfileLogic(other, s).UserTokenList()
	require.NoError(t, err)
	require.Zero(t, foreign.Code)
	require.Empty(t, foreign.List)
}

func TestOrganizationNameValidation(t *testing.T) {
	for _, invalid := range []string{" ", "<tag>", "line\nbreak", strings.Repeat("名", 65)} {
		_, err := validateOrgName(invalid)
		require.Error(t, err)
	}
	name, err := validateOrgName("  " + strings.Repeat("名", 64) + "  ")
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("名", 64), name)
}

func TestOrganizationListUsesLocalTime(t *testing.T) {
	s := newTestSvcCtxDB(t)
	s.OrganizationModel = model.NewOrganizationModel(s.MongoDB)
	// With CI's Asia/Shanghai timezone this crosses a date and year boundary.
	created := time.Date(2025, 12, 31, 17, 1, 2, 0, time.UTC)
	_, err := s.MongoDB.Collection("organization").InsertOne(t.Context(), model.Organization{
		Name: "sample", CreateTime: created,
	})
	require.NoError(t, err)
	got, err := NewOrganizationListLogic(t.Context(), s).OrganizationList(&types.PageReq{Page: 1, PageSize: 10})
	require.NoError(t, err)
	require.Zero(t, got.Code)
	require.Len(t, got.List, 1)
	require.Equal(t, created.Local().Format(time.DateTime), got.List[0].CreateTime)
}

func TestNotificationSettingsRoundTrip(t *testing.T) {
	s := newTestSvcCtxDB(t)
	var req types.HighRiskFilterConfigSaveReq
	require.NoError(t, json.Unmarshal([]byte(`{"enabled":true,"highRiskPorts":[443,80],"highRiskPocSeverities":["严重","high","高危"]}`), &req))
	saved, err := NewHighRiskFilterConfigSaveLogic(t.Context(), s).HighRiskFilterConfigSave(&req)
	require.NoError(t, err)
	require.Zero(t, saved.Code)
	read, err := NewHighRiskFilterConfigGetLogic(t.Context(), s).HighRiskFilterConfigGet()
	require.NoError(t, err)
	require.Zero(t, read.Code)
	require.Equal(t, []int{443, 80}, read.Config.HighRiskPorts)
	require.Equal(t, []string{"critical", "high"}, read.Config.HighRiskPocSeverities)

	// Reading with the same Go type can silently hide a missing BSON tag.
	var raw bson.M
	require.NoError(t, s.MongoDB.Collection("system_config").FindOne(t.Context(),
		bson.M{"key": "high_risk_filter_config"}).Decode(&raw))
	config, ok := raw["config"].(bson.M)
	require.True(t, ok)
	require.Equal(t, bson.A{int32(443), int32(80)}, config["high_risk_ports"])
	require.Equal(t, bson.A{"critical", "high"}, config["high_risk_poc_severities"])
}

func TestNotificationChannelTemplateAndTypes(t *testing.T) {
	s := newTestSvcCtxDB(t)
	s.NotifyConfigModel = model.NewNotifyConfigStore(s.MongoDB, "fixture-notice-store")
	save := NewNotifyConfigSaveLogic(t.Context(), s)
	var req types.NotifyConfigSaveReq
	require.NoError(t, json.Unmarshal([]byte(`{
		"provider":"webhook","config":"{\"url\":\"https://example.invalid/hook\"}","status":"enable","messageTemplate":"summary",
		"highRiskFilter":{"enabled":true,"highRiskPorts":["443",80],
			"highRiskPocSeverities":["中危","low","低危","high"]}
	}`), &req))
	for range 2 {
		resp, err := save.NotifyConfigSave(&req)
		require.NoError(t, err)
		require.Zero(t, resp.Code, resp.Msg)
		doc, err := s.NotifyConfigModel.FindByProvider(t.Context(), req.Provider)
		require.NoError(t, err)
		require.NotNil(t, doc)
		require.NotNil(t, doc.HighRiskFilter)
		require.Equal(t, []int{443, 80}, doc.HighRiskFilter.HighRiskPorts)
		require.Equal(t, []string{"medium", "low", "high"}, doc.HighRiskFilter.HighRiskPocSeverities)
		// Preserve the original template on edits. Delivery adds the high-risk details.
		require.Equal(t, "summary", doc.MessageTemplate)
		req.Revision = doc.EditRevision()
		req.Id, req.MessageTemplate = doc.Id.Hex(), doc.MessageTemplate
	}
}
