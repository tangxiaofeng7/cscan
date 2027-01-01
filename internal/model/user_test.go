package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	"golang.org/x/crypto/bcrypt"
)

func TestValidatePasswordStrength(t *testing.T) {
	tests := []struct {
		name     string
		password string
		wantErr  bool
	}{
		{"空字符串", "", true},
		{"少于8位", "Abc123", true},
		{"正好8位合法", "Abc12345", false},
		{"缺大写", "abc12345", true},
		{"缺小写", "ABC12345", true},
		{"缺数字", "Abcdefgh", true},
		{"全部满足", "Test1234", false},
		{"包含特殊字符", "Test@123", false},
		{"超长密码", "Test1234567890ABCDEF", false},
		{"Unicode字符", "Test123中文", false},
		{"少于八个字符但超过八字节", "Ab1中文", true},
		{"正好72字节", "Ab1" + strings.Repeat("文", 23), false},
		{"超过72字节", "Ab1" + strings.Repeat("文", 23) + "X", true},
		{"Unicode大写数字", "Тест1234", true}, // 西里尔字母Т不匹配A-Z，验证前后端一致性
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidatePasswordStrength(tt.password)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidatePasswordStrength(%q) error=%v, wantErr=%v", tt.password, err, tt.wantErr)
			}
		})
	}
}

func TestAccountSessionVersion(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	account := &User{Id: primitive.NewObjectID(), Role: RoleUser, Status: StatusEnable, SessionVersion: 5}
	for _, tc := range []struct {
		name   string
		edit   bson.M
		revoke bool
	}{
		{"profile only", bson.M{"username": "new", "status": StatusEnable, "role": RoleUser}, false},
		{"status", bson.M{"status": StatusDisable}, true},
		{"role", bson.M{"role": RoleAdmin}, true},
		{"password", bson.M{"password": "opaque-fixture"}, true},
		{"role and status", bson.M{"role": RoleAdmin, "status": StatusDisable}, true},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			m := NewUserModel(mt.DB)
			mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}))
			require.NoError(mt, m.UpdateAccount(mt.Context(), account, tc.edit))
			command := mt.GetStartedEvent().Command.Lookup("updates", "0").Document()
			require.Equal(mt, account.Id, command.Lookup("q", "_id").ObjectID())
			require.Equal(mt, account.SessionVersion, command.Lookup("q", "session_version").Int64())
			require.Equal(mt, account.Role, command.Lookup("q", "role").StringValue())
			require.Equal(mt, account.Status, command.Lookup("q", "status").StringValue())
			if tc.revoke {
				require.EqualValues(mt, 1, command.Lookup("u", "$inc", "session_version").Int64())
			} else {
				require.Zero(mt, command.Lookup("u", "$inc").Type)
			}
		})
	}
	mt.Run("old document and stale edit", func(mt *mtest.T) {
		m := NewUserModel(mt.DB)
		mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0}))
		prior := &User{Id: account.Id, Status: StatusEnable}
		err := m.UpdateAccount(mt.Context(), prior, bson.M{"status": StatusDisable})
		require.ErrorIs(mt, err, mongo.ErrNoDocuments)
		filter := mt.GetStartedEvent().Command.Lookup("updates", "0", "q").Document()
		require.EqualValues(mt, 0, filter.Lookup("session_version", "$in", "0").Int64())
		require.Equal(mt, bson.TypeNull, filter.Lookup("session_version", "$in", "1").Type)
	})
	mt.Run("minimal session read", func(mt *mtest.T) {
		m := NewUserModel(mt.DB)
		mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+"."+UserCollection, mtest.FirstBatch,
			bson.D{{Key: "_id", Value: account.Id}, {Key: "status", Value: StatusEnable}, {Key: "session_version", Value: account.SessionVersion}}))
		user, err := m.FindSessionByID(mt.Context(), account.Id)
		require.NoError(mt, err)
		require.Equal(mt, account.SessionVersion, user.SessionVersion)
		require.Equal(mt, RoleUser, user.EffectiveRole())
		projection := mt.GetStartedEvent().Command.Lookup("projection").Document()
		for _, key := range []string{"username", "role", "status", "session_version"} {
			require.EqualValues(mt, 1, projection.Lookup(key).AsInt64())
		}
		require.Zero(mt, projection.Lookup("password").Type)
	})
}

func TestHashPassword(t *testing.T) {
	password := "Test1234"
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if len(hash) == 0 {
		t.Error("Hash should not be empty")
	}
	if hash == password {
		t.Error("Hash should not equal plaintext")
	}
	if cost, err := bcrypt.Cost([]byte(hash)); err != nil || cost < bcrypt.DefaultCost {
		t.Fatal("password storage must use bcrypt with at least the default cost")
	}
	second, err := HashPassword(password)
	if err != nil || second == hash {
		t.Fatal("each password needs an independent salt")
	}
}

func TestHashPasswordRejectsUnrepresentableInput(t *testing.T) {
	// bcrypt limits the encoded byte count, not the number of characters.
	if hash, err := HashPassword(strings.Repeat("界", 25)); err == nil || hash != "" {
		t.Fatal("do not persist an invalid or truncated credential")
	}
}

func TestCheckPassword(t *testing.T) {
	password := "Test1234"
	hash, _ := HashPassword(password)

	tests := []struct {
		name     string
		input    string
		expected bool
	}{
		{"正确密码", password, true},
		{"错误密码", "Wrong123", false},
		{"空字符串", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := CheckPassword(tt.input, hash)
			if result != tt.expected {
				t.Errorf("CheckPassword(%q) = %v, want %v", tt.input, result, tt.expected)
			}
		})
	}
}

func TestAccountAdminRemovalFence(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	admin := &User{Id: primitive.NewObjectID(), Username: "fixture", Role: RoleAdmin, Status: StatusEnable}
	ok := mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1})
	failure := mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "mock storage error"})
	for _, stage := range []string{"reservation", "count", "marker replaced"} {
		mt.Run(stage, func(mt *mtest.T) {
			switch stage {
			case "reservation":
				mt.AddMockResponses(failure, ok)
			case "count":
				mt.AddMockResponses(ok, failure, ok)
			default:
				mt.AddMockResponses(ok, mtest.CreateCursorResponse(0, "test.user", mtest.FirstBatch, bson.D{{Key: "n", Value: 1}}),
					mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0}), ok)
			}
			err := NewUserModel(mt.DB).DeleteAccount(mt.Context(), admin)
			require.Error(mt, err)
			events := mt.GetAllStartedEvents()
			require.GreaterOrEqual(mt, len(events), 2)
			start := events[0].Command
			marker := start.Lookup("updates", "0", "u", "$set", "admin_removal").ObjectID()
			require.False(mt, marker.IsZero())
			require.Equal(mt, "majority", start.Lookup("writeConcern", "w").StringValue())
			cleanup := events[len(events)-1].Command.Lookup("updates", "0").Document()
			require.Equal(mt, admin.Id, cleanup.Lookup("q", "_id").ObjectID())
			require.Equal(mt, marker, cleanup.Lookup("q", "admin_removal").ObjectID())
			require.NotZero(mt, cleanup.Lookup("u", "$unset", "admin_removal").Type)
			if stage == "marker replaced" {
				require.ErrorIs(mt, err, mongo.ErrNoDocuments)
				require.Len(mt, events, 4)
				count, remove := events[1].Command, events[2].Command
				require.Equal(mt, "majority", count.Lookup("readConcern", "level").StringValue())
				require.Equal(mt, marker, remove.Lookup("deletes", "0", "q", "admin_removal").ObjectID())
				require.Equal(mt, "majority", remove.Lookup("writeConcern", "w").StringValue())
			}
		})
	}
}

// A successful first batch must not turn a later read failure into a partial list.
func TestAccountListCursorError(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, name := range []string{"user", "role"} {
		mt.Run(name, func(mt *mtest.T) {
			mt.AddMockResponses(
				mtest.CreateCursorResponse(25, "test."+name, mtest.FirstBatch, bson.D{{Key: "_id", Value: primitive.NewObjectID()}}),
				mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "interrupted"}),
				mtest.CreateSuccessResponse(),
			)
			if name == "user" {
				list, err := NewUserModel(mt.DB).Find(mt.Context(), bson.M{}, 1, 10)
				require.Error(mt, err)
				require.Nil(mt, list)
			} else {
				list, err := NewRoleModel(mt.DB).FindAll(mt.Context())
				require.Error(mt, err)
				require.Nil(mt, list)
			}
			events := mt.GetAllStartedEvents()
			require.GreaterOrEqual(mt, len(events), 2)
			require.Equal(mt, "getMore", events[1].CommandName)
		})
	}
}
