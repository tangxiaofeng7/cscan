package logic

import (
	"fmt"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	"go.mongodb.org/mongo-driver/mongo/readpref"
)

func TestSettingsReadFailure(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	failed := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "read failed"})
	for _, tc := range []struct {
		name, collection string
		read             func(*mtest.T, *svc.ServiceContext) int
	}{
		{"branding", "system_config", func(mt *mtest.T, s *svc.ServiceContext) int {
			r, err := NewBrandingConfigGetLogic(mt.Context(), s).BrandingConfigGet()
			require.NoError(mt, err)
			return r.Code
		}},
		{"notification", "system_config", func(mt *mtest.T, s *svc.ServiceContext) int {
			r, err := NewHighRiskFilterConfigGetLogic(mt.Context(), s).HighRiskFilterConfigGet()
			require.NoError(mt, err)
			return r.Code
		}},
		{"AI", "api_config", func(mt *mtest.T, s *svc.ServiceContext) int {
			r, err := NewAIConfigLogic(mt.Context(), s).GetConfig()
			require.NoError(mt, err)
			return r.Code
		}},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			s := &svc.ServiceContext{MongoDB: mt.DB, MongoClient: mt.Client}
			s.Config.Mongo.DbName = mt.DB.Name()
			mt.AddMockResponses(failed, reportCursor(tc.collection))
			require.Equal(mt, 500, tc.read(mt, s))
			require.Zero(mt, tc.read(mt, s))
		})
	}
	mt.Run("no write after inconclusive read", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB}
		mt.AddMockResponses(failed, mtest.CreateSuccessResponse())
		r, err := NewAIConfigLogic(mt.Context(), s).SaveConfig(&types.AIConfigSaveReq{})
		require.NoError(mt, err)
		require.Equal(mt, 500, r.Code)
		require.Len(mt, mt.GetAllStartedEvents(), 1)
	})
}

func registrationService(mt *mtest.T) *svc.ServiceContext {
	s := &svc.ServiceContext{MongoDB: mt.DB, MongoClient: mt.Client, UserModel: model.NewUserModel(mt.DB)}
	s.Config.Mongo.DbName = mt.DB.Name()
	return s
}

func registrationSettingsMock(enabled, approval bool) bson.D {
	return reportCursor("system_config", bson.D{
		{Key: "_id", Value: "settings"},
		{Key: "key", Value: registrationConfigKey},
		{Key: "config", Value: bson.M{"enabled": enabled, "requireApproval": approval}},
	})
}

func completionMock(value any) bson.D {
	return reportCursor("system_config", bson.D{
		{Key: "_id", Value: "legacy-marker"},
		{Key: "key", Value: firstDeployCompletedKey}, {Key: "value", Value: value},
	})
}

func setupCode(mt *mtest.T, s *svc.ServiceContext, register bool) int {
	if !register {
		status, err := NewSystemStatusLogic(mt.Context(), s).Check()
		require.NoError(mt, err)
		if status.Code != 0 {
			require.False(mt, status.IsFirstDeploy)
			require.False(mt, status.RegisterEnabled)
		}
		return status.Code
	}
	result, err := NewUserRegisterLogic(mt.Context(), s).Register(&types.RegisterReq{Username: "sample", Password: "Example1234"})
	if err != nil {
		var code *xerr.CodeError
		require.ErrorAs(mt, err, &code)
		require.NotContains(mt, code.Msg, "mock-internal")
		return code.Code
	}
	return result.Code
}

func setupCommands(mt *mtest.T, name string) []bson.Raw {
	var commands []bson.Raw
	for _, event := range mt.GetAllStartedEvents() {
		if event.CommandName == name {
			commands = append(commands, event.Command)
		}
	}
	return commands
}

func TestSetupRejectsUncertainState(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	failed := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "mock-internal"})
	empty := reportCursor("system_config")
	key := bson.E{Key: "key", Value: firstDeployCompletedKey}
	flag := bson.D{{Key: "_id", Value: "legacy-marker"}, key, {Key: "value", Value: false}}
	for _, test := range []struct {
		name    string
		replies []bson.D
	}{
		{"settings-read", []bson.D{failed}},
		{"flag-read", []bson.D{empty, failed}},
		{"flag-missing-id", []bson.D{empty, reportCursor("system_config", flag[1:])}},
		{"flag-duplicate-id", []bson.D{empty, reportCursor("system_config", append(flag, flag[0]))}},
		{"flag-number", []bson.D{empty, completionMock(int32(0))}},
		{"flag-null", []bson.D{empty, completionMock(nil)}},
		{"flag-string", []bson.D{empty, completionMock("false")}},
		{"flag-missing", []bson.D{empty, reportCursor("system_config", bson.D{key})}},
		{"flag-array-key", []bson.D{empty, reportCursor("system_config", bson.D{{Key: "key", Value: bson.A{firstDeployCompletedKey}}, {Key: "value", Value: false}})}},
		{"flag-duplicate", []bson.D{empty, reportCursor("system_config", flag, flag)}},
		{"flag-duplicate-field", []bson.D{empty, reportCursor("system_config", append(flag, bson.E{Key: "value", Value: true}))}},
		{"count-read", []bson.D{empty, empty, failed}},
	} {
		for _, register := range []bool{false, true} {
			mt.Run(fmt.Sprintf("%s/register=%t", test.name, register), func(mt *mtest.T) {
				mt.AddMockResponses(test.replies...)
				require.Equal(mt, 500, setupCode(mt, registrationService(mt), register))
				require.Len(mt, mt.GetAllStartedEvents(), len(test.replies))
				for _, name := range []string{"insert", "update", "createIndexes"} {
					require.Empty(mt, setupCommands(mt, name))
				}
			})
		}
	}
}

func TestCompletedSetupRegistrationPolicy(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name              string
		enabled, approval bool
		status            string
	}{{"closed", false, false, ""}, {"approve", true, true, "pending"}, {"open", true, false, "enable"}} {
		mt.Run(tc.name, func(mt *mtest.T) {
			s := registrationService(mt)
			cfg := registrationSettingsMock(tc.enabled, tc.approval)
			mt.AddMockResponses(cfg, completionMock(true))
			status, err := NewSystemStatusLogic(mt.Context(), s).Check()
			require.NoError(mt, err)
			require.Zero(mt, status.Code)
			require.False(mt, status.IsFirstDeploy)
			require.True(mt, status.HasUsers)
			require.Equal(mt, tc.enabled, status.RegisterEnabled)
			mt.AddMockResponses(cfg, completionMock(true), reportCursor("user"), mtest.CreateSuccessResponse())
			result, err := NewUserRegisterLogic(mt.Context(), s).Register(&types.RegisterReq{Username: "sample", Password: "Example1234"})
			require.Empty(mt, setupCommands(mt, "aggregate"))
			require.Empty(mt, setupCommands(mt, "createIndexes"))
			if !tc.enabled {
				var code *xerr.CodeError
				require.ErrorAs(mt, err, &code)
				require.Equal(mt, 403, code.Code)
				require.Empty(mt, setupCommands(mt, "insert"))
				return
			}
			require.NoError(mt, err)
			require.Equal(mt, tc.status, result.Status)
			writes := setupCommands(mt, "insert")
			require.Len(mt, writes, 1)
			doc := writes[0].Lookup("documents", "0").Document()
			require.Equal(mt, "user", doc.Lookup("role").StringValue())
			require.Equal(mt, tc.status, doc.Lookup("status").StringValue())
			require.Zero(mt, doc.Lookup("first_deploy").Type)
		})
	}
}

func TestFirstSetupUniqueClaim(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	empty := reportCursor("system_config")
	noUsers := reportCursor("user")
	ok := mtest.CreateSuccessResponse()
	failed := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "mock-internal"})
	duplicate := mtest.CreateWriteErrorsResponse(mtest.WriteError{Index: 0, Code: 11000, Message: "mock-internal"})
	for _, test := range []struct {
		name                  string
		marker, index, insert bson.D
		code                  int
	}{
		{"winner", empty, ok, ok, 0},
		{"legacy-false", completionMock(false), ok, ok, 0},
		{"index-failure", empty, failed, ok, 500},
		{"insert-failure", empty, ok, failed, 500},
		{"concurrent-loser", empty, ok, duplicate, 409},
	} {
		mt.Run(test.name, func(mt *mtest.T) {
			s := registrationService(mt)
			mt.AddMockResponses(empty, test.marker, noUsers)
			status, err := NewSystemStatusLogic(mt.Context(), s).Check()
			require.NoError(mt, err)
			require.Zero(mt, status.Code)
			require.True(mt, status.IsFirstDeploy)
			require.True(mt, status.RegisterEnabled)
			require.False(mt, status.HasUsers)
			mt.AddMockResponses(empty, test.marker, noUsers, noUsers, test.index, test.insert, ok)
			require.Equal(mt, test.code, setupCode(mt, s, true))
			indexes := setupCommands(mt, "createIndexes")
			require.Len(mt, indexes, 1)
			require.Equal(mt, "user", indexes[0].Lookup("createIndexes").StringValue())
			specs, err := indexes[0].Lookup("indexes").Array().Values()
			require.NoError(mt, err)
			byField := make(map[string]bson.Raw)
			for _, spec := range specs {
				index := spec.Document()
				require.True(mt, index.Lookup("unique").Boolean())
				fields, err := index.Lookup("key").Document().Elements()
				require.NoError(mt, err)
				require.Len(mt, fields, 1)
				require.Equal(mt, int32(1), fields[0].Value().Int32())
				byField[fields[0].Key()] = index
			}
			require.Contains(mt, byField, "username")
			require.Contains(mt, byField, "role")
			require.Contains(mt, byField, "first_deploy")
			require.True(mt, byField["first_deploy"].Lookup("partialFilterExpression", "first_deploy").Boolean())
			require.Equal(mt, "superadmin", byField["role"].Lookup("partialFilterExpression", "role").StringValue())
			changes := setupCommands(mt, "update")
			if test.code == 0 {
				require.Len(mt, changes, 1)
				require.Equal(mt, firstDeployCompletedKey, changes[0].Lookup("updates", "0", "q", "key").StringValue())
				update := changes[0].Lookup("updates", "0").Document()
				if test.name == "legacy-false" {
					require.False(mt, update.Lookup("upsert").Boolean())
					require.Equal(mt, "legacy-marker", update.Lookup("q", "_id").StringValue())
					require.True(mt, update.Lookup("u", "$set", "value").Boolean())
				} else {
					require.True(mt, update.Lookup("upsert").Boolean())
					require.Equal(mt, "system_config:"+firstDeployCompletedKey, update.Lookup("q", "_id").StringValue())
					require.True(mt, update.Lookup("u", "$setOnInsert", "value").Boolean())
				}
			} else {
				require.Empty(mt, changes)
			}
			inserts := setupCommands(mt, "insert")
			if test.name == "index-failure" {
				require.Empty(mt, inserts)
				return
			}
			require.Len(mt, inserts, 1)
			doc := inserts[0].Lookup("documents", "0").Document()
			require.Equal(mt, "superadmin", doc.Lookup("role").StringValue())
			require.Equal(mt, "enable", doc.Lookup("status").StringValue())
			require.True(mt, doc.Lookup("first_deploy").Boolean())
			require.False(mt, doc.Lookup("_id").ObjectID().IsZero())
			require.True(mt, model.CheckPassword("Example1234", doc.Lookup("password").StringValue()))
		})
	}
}

func TestExistingUsersSealSetup(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	empty := reportCursor("system_config")
	present := reportCursor("user", bson.D{{Key: "n", Value: int32(2)}})
	ok := mtest.CreateSuccessResponse()
	failed := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "mock-internal"})
	for _, register := range []bool{false, true} {
		mt.Run(fmt.Sprintf("registration=%t", register), func(mt *mtest.T) {
			s := registrationService(mt)
			require.Equal(mt, readpref.PrimaryMode, primaryDatabase(s).ReadPreference().Mode())
			mt.AddMockResponses(empty, empty, present, ok)
			if register {
				require.Equal(mt, 403, setupCode(mt, s, true))
			} else {
				status, err := NewSystemStatusLogic(mt.Context(), s).Check()
				require.NoError(mt, err)
				require.Zero(mt, status.Code)
				require.False(mt, status.IsFirstDeploy)
				require.True(mt, status.HasUsers)
				require.False(mt, status.RegisterEnabled)
			}
			require.Empty(mt, setupCommands(mt, "createIndexes"))
			require.Empty(mt, setupCommands(mt, "insert"))
			writes := setupCommands(mt, "update")
			require.Len(mt, writes, 1)
			require.Equal(mt, "system_config", writes[0].Lookup("update").StringValue())
			update := writes[0].Lookup("updates", "0").Document()
			require.Equal(mt, firstDeployCompletedKey, update.Lookup("q", "key").StringValue())
			require.True(mt, update.Lookup("u", "$setOnInsert", "value").Boolean())
			require.Equal(mt, "system_config:"+firstDeployCompletedKey, update.Lookup("q", "_id").StringValue())
			require.True(mt, update.Lookup("upsert").Boolean())
		})
	}
	mt.Run("repair-after-marker-failure", func(mt *mtest.T) {
		s := registrationService(mt)
		noUsers := reportCursor("user")
		mt.AddMockResponses(empty, empty, noUsers, noUsers, ok, ok, failed)
		require.Zero(mt, setupCode(mt, s, true))
		require.Len(mt, setupCommands(mt, "update"), 1)
		mt.AddMockResponses(empty, empty, present, ok)
		require.Equal(mt, 403, setupCode(mt, s, true))
		require.Len(mt, setupCommands(mt, "update"), 2)
		require.Len(mt, setupCommands(mt, "insert"), 1)
		require.Len(mt, setupCommands(mt, "createIndexes"), 1)
	})
}
