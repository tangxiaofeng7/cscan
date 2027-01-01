package logic

import (
	"context"
	"fmt"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestNotifyChannelRevisionMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	store := model.NewNotifyConfigStore(db, "fixture-notice-store")
	s := &svc.ServiceContext{NotifyConfigModel: store}
	save := NewNotifyConfigSaveLogic(ctx, s)
	remove := NewNotifyConfigDeleteLogic(ctx, s)
	create := func() types.NotifyConfig {
		t.Helper()
		require.NoError(t, store.CreateChannel(ctx, &model.NotifyConfig{
			Name: "original", Provider: "mock", Config: `{"secret":"fixture-private"}`, Status: "disable",
		}))
		list, err := NewNotifyConfigListLogic(ctx, s).NotifyConfigList()
		require.NoError(t, err)
		require.Len(t, list.List, 1)
		require.NotContains(t, list.List[0].Config, "fixture-private")
		return list.List[0]
	}
	row := create()
	firstRead, err := store.FindById(ctx, row.Id)
	require.NoError(t, err)
	require.NotNil(t, firstRead)
	erase := func(rev string, want int) {
		t.Helper()
		resp, err := remove.NotifyConfigDelete(&types.NotifyConfigDeleteReq{Id: row.Id, Revision: rev})
		require.NoError(t, err)
		require.Equal(t, want, resp.Code)
	}
	rename := func(rev string, want int) {
		t.Helper()
		resp, err := save.NotifyConfigSave(&types.NotifyConfigSaveReq{
			Id: row.Id, Revision: rev, Provider: "mock", Name: "renamed", Status: "disable", Config: "{}", KeepConfig: true,
		})
		require.NoError(t, err)
		require.Equal(t, want, resp.Code)
	}
	rename("", 409)
	erase("", 409)
	rename(row.Revision, 0)
	rename(row.Revision, 409)
	erase(row.Revision, 409)
	// The document can also change between the API check and the write.
	require.ErrorIs(t, store.Delete(ctx, firstRead), mongo.ErrNoDocuments)
	require.ErrorIs(t, store.UpdateChannel(ctx, firstRead, bson.M{"name": "stale"}), mongo.ErrNoDocuments)
	current, err := NewNotifyConfigListLogic(ctx, s).NotifyConfigList()
	require.NoError(t, err)
	require.Len(t, current.List, 1)
	latest := current.List[0]
	require.NotEmpty(t, row.Revision)
	require.NotEqual(t, row.Revision, latest.Revision)
	require.Equal(t, "renamed", latest.Name)
	erase(latest.Revision, 0)
	erase(latest.Revision, 409)
	replacement := create()
	require.Equal(t, row.Id, replacement.Id)
	require.NotEqual(t, latest.Revision, replacement.Revision)
	rename(latest.Revision, 409)
	erase(latest.Revision, 409)
	// The mock channel is unregistered. Even if the guard regresses this
	// fixture has no real provider, address or transport.
	test, err := NewNotifyConfigTestLogic(ctx, s).NotifyConfigTest(&types.NotifyConfigTestReq{
		Id: row.Id, Revision: latest.Revision, Provider: "mock", Config: "{}",
	})
	require.NoError(t, err)
	require.Equal(t, 409, test.Code)
	stored, err := store.FindById(ctx, row.Id)
	require.NoError(t, err)
	require.NotNil(t, stored)
	require.Equal(t, "original", stored.Name)
	require.Equal(t, `{"secret":"fixture-private"}`, stored.Config)
	erase(replacement.Revision, 0)
	// An existing installation may have neither revision nor update time.
	_, err = db.Collection("notify_config").InsertOne(ctx, bson.M{
		"_id": firstRead.Id, "name": "legacy", "provider": "mock", "status": "disable", "config": "{}",
	})
	require.NoError(t, err)
	old, err := NewNotifyConfigListLogic(ctx, s).NotifyConfigList()
	require.NoError(t, err)
	require.Len(t, old.List, 1)
	require.NotEmpty(t, old.List[0].Revision)
	rename(old.List[0].Revision, 0)
	erase(old.List[0].Revision, 409)
	migrated, err := store.FindById(ctx, row.Id)
	require.NoError(t, err)
	require.NotNil(t, migrated)
	require.NotEmpty(t, migrated.Revision)
	erase(migrated.EditRevision(), 0)
}

func TestSettingsOptionalFields(t *testing.T) {
	for _, test := range []struct {
		body    string
		present bool
	}{
		{`{"name":"sample"}`, false},
		{`{"name":"sample","avatar":"","description":""}`, true},
	} {
		var profile types.UserProfileUpdateReq
		var role types.RoleUpdateReq
		for _, payload := range []any{&profile, &role} {
			req := httptest.NewRequest("POST", "/", strings.NewReader(test.body))
			req.Header.Set("Content-Type", "application/json")
			require.NoError(t, httpx.Parse(req, payload))
		}
		require.Equal(t, test.present, profile.Avatar != nil)
		require.Equal(t, test.present, role.Description != nil)
	}
}

// Explicit opt-in to a disposable loopback MongoDB, with no application server.
func TestSettingsRoundTripMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://"+net.JoinHostPort("127.0.0.1", port)).SetDirect(true))
	require.NoError(t, err)
	// Cleanup runs after the test context is canceled. Give each operation
	// its own deadline so a failed drop cannot prevent disconnection.
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := client.Disconnect(cleanup); err != nil {
			t.Errorf("disconnect settings fixture: %T", err)
		}
	})
	db := client.Database("settings_" + primitive.NewObjectID().Hex())
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := db.Drop(cleanup); err != nil {
			t.Errorf("drop settings fixture database: %T", err)
		}
	})
	owner := primitive.NewObjectID()
	ctx = context.WithValue(ctx, middleware.RoleKey, model.RoleAdmin)
	ctx = context.WithValue(ctx, middleware.UserIdKey, owner.Hex())
	s := &svc.ServiceContext{MongoClient: client, MongoDB: db, UserModel: model.NewUserModel(db),
		OrganizationModel: model.NewOrganizationModel(db), RoleModel: model.NewRoleModel(db), NotifyConfigModel: model.NewNotifyConfigStore(db, "fixture-notice-store")}
	s.Config.Mongo.DbName = db.Name()
	s.Config.AIConfigKey = "fixture storage key"
	require.NoError(t, s.RoleModel.EnsureBuiltInRoles(ctx))
	require.NoError(t, s.RoleModel.Insert(ctx, &model.Role{Name: "reviewer", MenuPaths: []string{"/dashboard"}}))
	users := []any{bson.M{"_id": owner, "username": "sample1", "status": "enable", "role": "admin", "avatar": "previous"}}
	for i := 2; i <= 101; i++ {
		doc := bson.M{"username": fmt.Sprintf("sample%d", i), "status": "enable"}
		if i == 101 {
			doc["role"] = "reviewer"
			doc["status"] = "pending"
		}
		users = append(users, doc)
	}
	_, err = db.Collection(model.UserCollection).InsertMany(ctx, users)
	require.NoError(t, err)

	t.Run("concurrent platform creates and late retries", func(t *testing.T) {
		start := make(chan struct{})
		codes := make(chan int, 8)
		create := func() int {
			res, err := NewOnlineAPILogic(ctx, s).ConfigSave(&types.APIConfigSaveReq{
				Platform: "sample", Key: "fixture", Status: "disable",
			})
			if err != nil {
				return -1
			}
			return res.Code
		}
		for i := 0; i < cap(codes); i++ {
			go func() {
				<-start
				codes <- create()
			}()
		}
		close(start)
		counts := make(map[int]int)
		for i := 0; i < cap(codes); i++ {
			counts[<-codes]++
		}
		require.Equal(t, map[int]int{0: 1, 409: 7}, counts)
		require.Equal(t, 409, create())
		n, err := db.Collection("api_config").CountDocuments(ctx, bson.M{"platform": "sample"})
		require.NoError(t, err)
		require.EqualValues(t, 1, n)
	})

	t.Run("legacy platform revision and stale edits", func(t *testing.T) {
		coll := db.Collection("api_config")
		id := primitive.NewObjectID()
		_, err := coll.InsertOne(ctx, bson.M{"_id": id, "platform": "legacy", "key": "fixture", "status": "disable"})
		require.NoError(t, err)
		logic := NewOnlineAPILogic(ctx, s)
		read := func() types.APIConfig {
			res, err := logic.ConfigList()
			require.NoError(t, err)
			require.Zero(t, res.Code)
			for _, row := range res.List {
				if row.Id == id.Hex() {
					return row
				}
			}
			t.Fatal("expected the original configuration")
			return types.APIConfig{}
		}
		original := read()
		require.Equal(t, "initial", original.Revision)
		require.Equal(t, "****", original.Key)
		require.Empty(t, original.Secret)
		save := func(req types.APIConfigSaveReq, code int) string {
			res, err := logic.ConfigSave(&req)
			require.NoError(t, err)
			require.Equal(t, code, res.Code)
			if code != 0 {
				require.Empty(t, res.Revision)
			}
			return res.Revision
		}
		save(types.APIConfigSaveReq{Platform: "legacy", Key: "other"}, 409)
		req := types.APIConfigSaveReq{Id: id.Hex(), Platform: "legacy", Revision: original.Revision, Key: "updated"}
		first := save(req, 0)
		require.Regexp(t, "^[0-9a-f]{24}$", first)
		require.Equal(t, first, read().Revision)
		req.Key = "stale"
		save(req, 409)
		req.Revision = ""
		save(req, 409)
		req.Revision = "invalid"
		save(req, 400)
		req.Revision, req.Key, req.Status = first, "", "disable"
		second := save(req, 0)
		require.NotEqual(t, first, second)
		require.Equal(t, second, read().Revision)
		save(req, 409)
		n, err := coll.CountDocuments(ctx, bson.M{"platform": "legacy"})
		require.NoError(t, err)
		require.EqualValues(t, 1, n)
		n, err = coll.CountDocuments(ctx, bson.M{
			"_id": id, "key": "", "secret": "", "sealed_credentials.has_key": true,
			"sealed_credentials.has_secret": false, "revision": second, "status": "disable",
		})
		require.NoError(t, err)
		require.EqualValues(t, 1, n)
		// Verify the saved value without issuing a provider request.
		req.Status, req.Revision = "enable", second
		third := save(req, 0)
		stored, err := model.NewAPIConfigModel(db).FindPlatformCredentials(ctx, "legacy", s.Config.AIConfigKey)
		require.NoError(t, err)
		require.NotNil(t, stored)
		require.Equal(t, third, stored.Revision)
		require.Equal(t, "updated", stored.Key)
		require.Empty(t, stored.Secret)
	})

	t.Run("paging_and_approval", func(t *testing.T) {
		query := NewUserListLogic(ctx, s)
		last, err := query.UserList(&types.UserListReq{Page: 11, PageSize: 10})
		require.NoError(t, err)
		require.Equal(t, 101, last.Total)
		require.Len(t, last.List, 1)
		req := &types.UserListReq{Page: 1, PageSize: 10, Role: "reviewer", Search: "sample101"}
		match, err := query.UserList(req)
		require.NoError(t, err)
		require.Equal(t, 1, match.Total)
		require.Equal(t, "pending", match.List[0].Status)
		_, err = NewUserApproveLogic(ctx, s).Approve(&types.UserApproveReq{Id: match.List[0].Id, Status: "enable"})
		require.NoError(t, err)
		match, err = query.UserList(req)
		require.NoError(t, err)
		require.Equal(t, "enable", match.List[0].Status)
		legacy, err := query.UserList(&types.UserListReq{Role: model.RoleUser})
		require.NoError(t, err)
		require.Equal(t, 99, legacy.Total)
	})
	t.Run("profile_avatar", func(t *testing.T) {
		profile := NewUserProfileLogic(ctx, s)
		replacement, empty := "/static/avatars/replacement.png", ""
		for _, step := range []struct {
			input *string
			want  string
		}{{nil, "previous"}, {&replacement, replacement}, {&empty, ""}} {
			result, err := profile.UserProfileUpdate(&types.UserProfileUpdateReq{Avatar: step.input})
			require.NoError(t, err)
			require.Zero(t, result.Code)
			current, err := profile.UserProfileGet()
			require.NoError(t, err)
			require.Equal(t, step.want, current.Avatar)
		}
	})
	t.Run("role_description", func(t *testing.T) {
		req := &types.RoleCreateReq{Name: "finance", DisplayName: "财务", Description: "old", IsSuperadmin: true}
		result, err := NewRoleCreateLogic(ctx, s).Create(req)
		require.NoError(t, err)
		require.Equal(t, 400, result.Code)
		req.IsSuperadmin = false
		result, err = NewRoleCreateLogic(ctx, s).Create(req)
		require.NoError(t, err)
		require.Zero(t, result.Code)
		empty := ""
		for _, step := range []struct {
			value *string
			want  string
		}{{nil, "old"}, {&empty, ""}} {
			current, err := s.RoleModel.FindByName(ctx, req.Name)
			require.NoError(t, err)
			result, err := NewRoleUpdateLogic(ctx, s).Update(&types.RoleUpdateReq{Name: req.Name, Revision: current.EditRevision(), DisplayName: &req.DisplayName, Description: step.value})
			require.NoError(t, err)
			require.Zero(t, result.Code)
			role, err := s.RoleModel.FindByName(ctx, req.Name)
			require.NoError(t, err)
			require.Equal(t, step.want, role.Description)
			require.False(t, role.IsSuperadmin)
		}
	})
	t.Run("deleted_organization", func(t *testing.T) {
		org := &model.Organization{Name: "sample"}
		require.NoError(t, s.OrganizationModel.Insert(ctx, org))
		require.NoError(t, s.OrganizationModel.Delete(ctx, org.Id.Hex()))
		change, err := NewOrganizationUpdateStatusLogic(ctx, s).OrganizationUpdateStatus(&types.OrganizationUpdateStatusReq{Id: org.Id.Hex(), Status: "disable"})
		require.NoError(t, err)
		require.Equal(t, 404, change.Code)
		del, err := NewOrganizationDeleteLogic(ctx, s).OrganizationDelete(&types.OrganizationDeleteReq{Id: org.Id.Hex()})
		require.NoError(t, err)
		require.Equal(t, 404, del.Code)
	})
	t.Run("rename_notice", func(t *testing.T) {
		item := &model.NotifyConfig{Provider: "mock", Name: "old", Config: `{"secret":"fixture"}`, MessageTemplate: "{{taskName}}", Status: "disable"}
		require.NoError(t, s.NotifyConfigModel.Insert(ctx, item))
		saved, err := NewNotifyConfigSaveLogic(ctx, s).NotifyConfigSave(&types.NotifyConfigSaveReq{
			Id: item.Id.Hex(), Revision: item.EditRevision(), Name: "new", Provider: item.Provider, KeepConfig: true, Config: maskNotifyConfigSensitive(item.Config),
			Status: item.Status, MessageTemplate: item.MessageTemplate,
		})
		require.NoError(t, err)
		require.Zero(t, saved.Code)
		row, err := s.NotifyConfigModel.FindById(ctx, item.Id.Hex())
		require.NoError(t, err)
		require.Equal(t, "new", row.Name)
		require.Equal(t, item.Config, row.Config)
		require.Equal(t, item.MessageTemplate, row.MessageTemplate)
	})
	t.Run("registration_state", func(t *testing.T) {
		reader := NewRegistrationConfigGetLogic(ctx, s)
		initial, err := reader.Get()
		require.NoError(t, err)
		require.False(t, initial.Configured)
		require.Empty(t, initial.Config.UpdateTime)
		require.True(t, initial.Config.RequireApproval)
		revision := initial.Revision
		for _, approval := range []bool{true, false} {
			saved, err := NewRegistrationConfigSaveLogic(ctx, s).Save(&types.RegistrationConfigSaveReq{Enabled: true, RequireApproval: approval, Revision: revision})
			require.NoError(t, err)
			current, err := reader.Get()
			require.NoError(t, err)
			require.True(t, current.Configured)
			require.Equal(t, saved.Config, current.Config)
			require.Zero(t, saved.Code)
			require.NotEqual(t, revision, saved.Revision)
			require.Equal(t, saved.Revision, current.Revision)
			revision = current.Revision
			result, err := NewUserRegisterLogic(ctx, s).Register(&types.RegisterReq{Username: fmt.Sprintf("review%t", approval), Password: "Example1234"})
			require.NoError(t, err)
			if approval {
				require.Equal(t, "pending", result.Status)
			} else {
				require.Equal(t, "enable", result.Status)
			}
		}
		_, err = db.Collection("system_config").UpdateOne(ctx, bson.M{"key": registrationConfigKey}, bson.M{"$unset": bson.M{"config": 1}})
		require.NoError(t, err)
		broken, err := reader.Get()
		require.NoError(t, err)
		require.NotZero(t, broken.Code)
		require.Nil(t, broken.Config)
		status, err := NewSystemStatusLogic(ctx, s).Check()
		require.NoError(t, err)
		require.NotZero(t, status.Code)
	})
}
