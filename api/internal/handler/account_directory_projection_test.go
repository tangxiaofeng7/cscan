package handler

import (
	"bytes"
	"encoding/json"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestAccountDirectoryProjectionMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "directory-manager", model.RoleSuperadmin)
	ctx := t.Context()
	users := a.s.MongoDB.Collection(model.UserCollection)
	id := primitive.NewObjectID()
	// Directory reads must work even when private fields cannot decode into model.User.
	_, err := users.InsertOne(ctx, bson.M{
		"_id": id, "username": "directory-member", "role": model.RoleUser,
		"status": model.StatusEnable, "avatar": "/static/avatars/member.png",
		"password": bson.M{"legacy": "private-password"}, "session_version": "private-revision",
		"email": bson.A{"private-email"}, "phone": bson.M{"value": "private-phone"},
		"scan_config": bson.M{"note": "private-config"}, "last_login_time": bson.A{"private-login"},
		"onboarding_done": "private-onboarding", "first_deploy": "private-deploy",
	})
	require.NoError(t, err)
	snapshot := func() bson.Raw {
		t.Helper()
		row, err := users.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		return row
	}
	before := snapshot()
	var reply json.RawMessage
	a.post(t, admin, "user/list", types.UserListReq{Search: "directory-member", Page: 1, PageSize: 10}, 0, &reply)
	var result types.UserListResp
	require.NoError(t, json.Unmarshal(reply, &result))
	require.Len(t, result.List, 1)
	require.Regexp(t, "^[0-9a-f]{64}$", result.List[0].Revision)
	require.JSONEq(t, `{
		"code": 0, "msg": "success", "total": 1,
		"list": [{
			"id": "`+id.Hex()+`", "username": "directory-member", "role": "user",
			"status": "enable", "avatar": "/static/avatars/member.png", "revision": "`+result.List[0].Revision+`"
		}]
	}`, string(reply))
	require.True(t, bytes.Equal(before, snapshot()), "directory read changed the stored account")
}
