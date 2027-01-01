package logic

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestTokenLabelPrivacyMongo(t *testing.T) {
	db := testdb.Open(t)
	s := &svc.ServiceContext{
		MongoDB: db, UserModel: model.NewUserModel(db), UserTokenModel: model.NewUserTokenModel(db),
	}
	tokens := s.UserTokenModel.Collection()
	fixture := func(t *testing.T) (*UserProfileLogic, primitive.ObjectID) {
		t.Helper()
		id := primitive.NewObjectID()
		owner := model.User{Id: id, Username: "owner-" + id.Hex(), Role: model.RoleSuperadmin, Status: model.StatusEnable}
		_, err := db.Collection(model.UserCollection).InsertOne(t.Context(), owner)
		require.NoError(t, err)
		ctx := context.WithValue(t.Context(), middleware.UserIdKey, id.Hex())
		ctx = context.WithValue(ctx, middleware.RoleKey, owner.Role)
		return NewUserProfileLogic(ctx, s), id
	}
	const marker = "private-label-fixture"
	labels := []string{"old " + model.PATPrefix + marker, model.MCPKeyPrefix + marker, "apiKey=" + marker, "Bearer " + marker}
	checkPrivate := func(t *testing.T, result any) {
		t.Helper()
		raw, err := json.Marshal(result)
		require.NoError(t, err)
		require.False(t, bytes.Contains(raw, []byte(marker)), "response disclosed a private token label")
	}
	request := func(name string) types.UserTokenCreateReq {
		return types.UserTokenCreateReq{
			Name: name, Kind: "api", ResourceMode: "account", ExpiresType: "permanent", Scopes: []string{"user:read"},
		}
	}
	t.Run("preview", func(t *testing.T) {
		profile, _ := fixture(t)
		ordinary := request("周报 API")
		preview, err := profile.PreviewToken(&ordinary)
		require.NoError(t, err)
		require.Zero(t, preview.Code)
		require.NotEmpty(t, preview.Routes)
		for _, label := range labels {
			req := request(label)
			reply, err := profile.PreviewToken(&req)
			require.NoError(t, err)
			checkPrivate(t, reply)
			require.Equal(t, 400, reply.Code)
		}
	})
	for _, kind := range []string{"api", "legacy"} {
		t.Run(kind, func(t *testing.T) {
			profile, owner := fixture(t)
			for _, label := range labels {
				req := request(label)
				if kind == "legacy" {
					req = types.UserTokenCreateReq{Name: label}
				}
				reply, err := profile.UserTokenCreate(&req)
				require.NoError(t, err)
				checkPrivate(t, reply)
				require.Equal(t, 400, reply.Code)
				require.True(t, reply.Token == "" && reply.Id == "")
			}
			count, err := tokens.CountDocuments(t.Context(), bson.M{"user_id": owner})
			require.NoError(t, err)
			require.Zero(t, count)
		})
	}
	t.Run("stored labels", func(t *testing.T) {
		profile, owner := fixture(t)
		ctx := t.Context()
		const ordinary = "周报 API"
		before := make(map[primitive.ObjectID]bson.Raw)
		read := func(id primitive.ObjectID) bson.Raw {
			t.Helper()
			raw, err := tokens.FindOne(ctx, bson.M{"_id": id}).Raw()
			require.NoError(t, err)
			return raw
		}
		for _, name := range append(labels, ordinary) {
			id := primitive.NewObjectID()
			_, err := tokens.InsertOne(ctx, bson.M{
				"_id": id, "user_id": owner, "name": name, "token_hash": id.Hex(),
				"status": model.StatusDisable, "scopes": bson.A{"user:read"},
			})
			require.NoError(t, err)
			before[id] = read(id)
		}
		for _, list := range []func() (*types.UserTokenListResp, error){profile.PersonalAPITokens, profile.UserTokenList} {
			reply, err := list()
			require.NoError(t, err)
			require.Zero(t, reply.Code)
			checkPrivate(t, reply)
			require.Len(t, reply.List, len(before))
			for _, row := range reply.List {
				id, err := primitive.ObjectIDFromHex(row.Id)
				require.NoError(t, err)
				require.Contains(t, before, id)
				want := "[redacted]"
				if before[id].Lookup("name").StringValue() == ordinary {
					want = ordinary
				}
				require.Equal(t, want, row.Name)
				require.Equal(t, model.StatusDisable, row.Status)
				require.Equal(t, []string{"user:read"}, row.Scopes)
			}
		}
		for id, raw := range before {
			require.True(t, bytes.Equal(raw, read(id)), "listing rewrote a historical token")
		}
	})
}

func TestDelegatedTokenLabelPrivacy(t *testing.T) {
	for name, want := range map[string]string{
		"Audit reports": "Audit reports", "token=private-label-fixture": "[redacted]",
	} {
		doc := mcpClientDoc{UserToken: model.UserToken{Name: name}}
		row := doc.client(primitive.NewObjectID(), clientReference{}, nil)
		require.Equal(t, want, row.Name)
		require.Equal(t, name, doc.Name)
	}
}
