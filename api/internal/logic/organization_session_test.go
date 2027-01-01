package logic

import (
	"context"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestOrganizationRegistrySessionMongo(t *testing.T) {
	s := newTestSvcCtxDB(t)
	s.UserModel = model.NewUserModel(s.MongoDB)
	s.OrganizationModel = model.NewOrganizationModel(s.MongoDB)
	ctx := t.Context()
	admin := primitive.NewObjectID()
	users, orgs := s.MongoDB.Collection(model.UserCollection), s.MongoDB.Collection("organization")
	_, err := users.InsertOne(ctx, bson.M{
		"_id": admin, "username": "manager", "role": model.RoleAdmin, "status": model.StatusEnable, "session_version": int64(4),
	})
	require.NoError(t, err)
	org := &model.Organization{Name: "Directory", BusinessApps: []string{"Internal"}}
	require.NoError(t, s.OrganizationModel.Insert(ctx, org))
	session := func(role string, version int64) context.Context {
		c := context.WithValue(ctx, middleware.UserIdKey, admin.Hex())
		c = context.WithValue(c, middleware.RoleKey, role)
		return context.WithValue(c, middleware.ContextKey("sessionVersion"), version)
	}
	current := session(model.RoleAdmin, 4)
	list := func(t *testing.T, c context.Context, private bool) {
		t.Helper()
		page, err := NewOrganizationListLogic(c, s).OrganizationList(&types.PageReq{})
		require.NoError(t, err)
		require.Zero(t, page.Code)
		require.Equal(t, 1, page.Total)
		require.Len(t, page.List, 1)
		require.Equal(t, org.Id.Hex(), page.List[0].Id)
		if private {
			require.Equal(t, &org.BusinessApps, page.List[0].BusinessApps)
		} else {
			require.Nil(t, page.List[0].BusinessApps)
		}
	}
	list(t, current, true)
	for name, c := range map[string]context.Context{
		"revoked session": session(model.RoleAdmin, 3),
		"changed role":    session(model.RoleSuperadmin, 4),
		"personal token":  context.WithValue(current, middleware.TokenIdKey, primitive.NewObjectID().Hex()),
	} {
		t.Run(name, func(t *testing.T) {
			list(t, c, false)
			info := NewOrganizationListLogic(c, s).Ownership(&types.OrganizationOwnershipReq{Id: org.Id.Hex(), ReferencesOnly: true})
			require.Equal(t, 403, info.Code)
			require.Empty(t, info.References)
			write, err := NewOrganizationSaveLogic(c, s).OrganizationSave(&types.OrganizationSaveReq{
				Id: org.Id.Hex(), Name: org.Name, Revision: org.EditRevision(), BusinessApps: []string{},
			})
			require.NoError(t, err)
			require.Equal(t, 403, write.Code)
		})
	}
	t.Run("unrelated private profile", func(t *testing.T) {
		_, err := users.UpdateByID(ctx, admin, bson.M{"$set": bson.M{"phone": bson.M{"invalid": true}}})
		require.NoError(t, err)
		list(t, current, true)
	})
	t.Run("internal fields are not directory data", func(t *testing.T) {
		_, err := orgs.UpdateByID(ctx, org.Id, bson.M{"$set": bson.M{"grant_revision": bson.A{org.Id}}})
		require.NoError(t, err)
		list(t, current, true)
	})
	t.Run("unprivileged view never decodes registry", func(t *testing.T) {
		_, err := orgs.UpdateByID(ctx, org.Id, bson.M{"$unset": bson.M{"grant_revision": ""}, "$set": bson.M{"business_apps": 1}})
		require.NoError(t, err)
		list(t, session(model.RoleUser, 4), false)
		list(t, context.WithValue(current, middleware.TokenIdKey, primitive.NewObjectID().Hex()), false)
	})
}
