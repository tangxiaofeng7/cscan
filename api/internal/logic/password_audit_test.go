package logic

import (
	"context"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestPasswordRevocationAuditMongo(t *testing.T) {
	for _, action := range []string{"password.change", "password.reset"} {
		t.Run(action, func(t *testing.T) {
			ctx, db := disposableReportDatabase(t)
			store := &svc.ServiceContext{MongoDB: db, UserModel: model.NewUserModel(db),
				UserTokenModel: model.NewUserTokenModel(db), RoleModel: model.NewRoleModel(db)}
			owner, other := primitive.NewObjectID(), primitive.NewObjectID()
			password := "Fixture1" + primitive.NewObjectID().Hex()
			next := "Changed2" + primitive.NewObjectID().Hex()
			hash, err := model.HashPassword(password)
			require.NoError(t, err)
			_, err = db.Collection(model.UserCollection).InsertOne(ctx, model.User{
				Id: owner, Username: "fixture", Role: model.RoleAdmin, Status: model.StatusEnable, Password: hash,
			})
			require.NoError(t, err)
			insert := func(id primitive.ObjectID, version int64, status string, scopes ...string) string {
				t.Helper()
				token := &model.UserToken{UserId: id, SessionVersion: version, Status: status,
					Scopes: scopes, TokenHash: primitive.NewObjectID().Hex(), Name: "client"}
				require.NoError(t, store.UserTokenModel.Insert(ctx, token))
				return token.Id.Hex()
			}
			want := []string{insert(owner, 0, "", model.MCPScope), insert(owner, 0, "", model.MCPScope)}
			insert(owner, 0, model.StatusDisable, model.MCPScope)
			insert(owner, 1, "", model.MCPScope)
			insert(other, 0, "", model.MCPScope)
			insert(owner, 0, "", "user:read")
			insert(owner, 0, "", model.MCPScope, "user:read")
			actor := owner
			if action == "password.change" {
				session := context.WithValue(ctx, middleware.UserIdKey, owner.Hex())
				resp, err := NewUserProfileLogic(session, store).UserPasswordChange(&types.UserPasswordChangeReq{
					OldPassword: password, NewPassword: next,
				})
				require.NoError(t, err)
				require.Zero(t, resp.Code)
			} else {
				actor = other
				session := context.WithValue(ctx, middleware.UserIdKey, actor.Hex())
				session = context.WithValue(session, middleware.RoleKey, model.RoleSuperadmin)
				resp, err := NewUserResetPasswordLogic(session, store).UserResetPassword(&types.UserResetPasswordReq{
					Id: owner.Hex(), NewPassword: next,
				})
				require.NoError(t, err)
				require.Zero(t, resp.Code)
			}
			cursor, err := db.Collection("mcp_audit").Find(ctx, bson.M{"action": "client.disable"})
			require.NoError(t, err)
			var events []bson.M
			require.NoError(t, cursor.All(ctx, &events))
			var got []string
			for _, row := range events {
				require.Equal(t, "success", row["outcome"])
				require.Equal(t, actor.Hex(), row["actor_id"])
				require.Equal(t, action, row["reason"])
				require.NotContains(t, row, "token_hash")
				require.NotContains(t, row, "password")
				id, ok := row["token_id"].(string)
				require.True(t, ok)
				got = append(got, id)
			}
			require.ElementsMatch(t, want, got)
			for _, id := range want {
				oid, err := primitive.ObjectIDFromHex(id)
				require.NoError(t, err)
				token, err := store.UserTokenModel.FindByIdAndUserId(ctx, oid, owner)
				require.NoError(t, err)
				require.NotNil(t, token)
				require.Equal(t, model.StatusDisable, token.Status)
			}
		})
	}
}
