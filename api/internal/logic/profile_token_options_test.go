package logic

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestProfileTokenExpiration(t *testing.T) {
	now := time.Unix(1700000000, 0)
	for _, test := range []struct {
		kind  string
		when  int64
		valid bool
	}{
		{"custom", 0, false},
		{"custom", now.Unix() - 1, false},
		{"custom", now.Unix(), false},
		{"custom", now.Unix() + 1, true},
		{"custom", 253402300800, false},
		{"permanent", now.Unix() + 1, false},
		{"permanent", 0, true},
		{"other", 0, false},
		{"", -1, false},
		{"", 0, true},
		{"", now.Unix() + 1, true},
	} {
		expiry, err := tokenExpiration(test.kind, test.when, now)
		require.Equal(t, test.valid, err == nil, "kind %q, expiry %d", test.kind, test.when)
		if !test.valid || test.when == 0 {
			require.Nil(t, expiry)
		} else {
			require.Equal(t, test.when, expiry.Unix())
		}
	}
	var req types.UserTokenCreateReq
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"name":"sample","expiresType":"custom","expiresAt":0}`))
	r.Header.Set("Content-Type", "application/json")
	require.NoError(t, httpx.Parse(r, &req))
	require.Equal(t, "custom", req.ExpiresType)
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, primitive.NewObjectID().Hex())
	logic := NewUserProfileLogic(ctx, nil)
	for _, invalid := range []types.UserTokenCreateReq{req, {Name: "  "}, {Name: strings.Repeat("测", 86)}} {
		res, err := logic.UserTokenCreate(&invalid)
		require.NoError(t, err)
		require.Equal(t, 400, res.Code)
	}
}

func TestProfileTokenQuota(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	owner, id := primitive.NewObjectID(), primitive.NewObjectID()
	ctx := context.WithValue(mt.Context(), middleware.UserIdKey, owner.Hex())
	past := time.Unix(1700000000, 0)
	expired := bson.D{
		{Key: "_id", Value: id}, {Key: "user_id", Value: owner}, {Key: "status", Value: model.StatusEnable},
		{Key: "expires_at", Value: past},
	}
	mt.Run("expiry overrides enabled state", func(mt *mtest.T) {
		service := testClientStore(mt)
		logic := NewUserProfileLogic(ctx, service)
		cursor := mtest.CreateCursorResponse(0, "test.user_tokens", mtest.FirstBatch, expired)
		mt.AddMockResponses(cursor, cursor)
		result, err := logic.UserTokenList()
		require.NoError(mt, err)
		require.Len(mt, result.List, 1)
		require.Equal(mt, "expired", result.List[0].Status)
		require.Equal(mt, past.Unix(), result.List[0].ExpiresAt)
		changed, err := logic.UserTokenSetStatus(&types.UserTokenSetStatusReq{Id: id.Hex(), Status: model.StatusEnable})
		require.NoError(mt, err)
		require.Equal(mt, 400, changed.Code)
		for _, event := range mt.GetAllStartedEvents() {
			require.NotEqual(mt, "update", event.CommandName)
		}
	})
	mt.Run("quota only includes current and permanent enabled records", func(mt *mtest.T) {
		service := testClientStore(mt)
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.user_tokens", mtest.FirstBatch, bson.D{{Key: "n", Value: 2}}))
		count, err := service.UserTokenModel.CountByUserId(ctx, owner, 0)
		require.NoError(mt, err)
		require.EqualValues(mt, 2, count)
		filter := mt.GetStartedEvent().Command.Lookup("pipeline", "0", "$match").Document()
		require.Equal(mt, owner, filter.Lookup("user_id").ObjectID())
		require.Equal(mt, model.StatusEnable, filter.Lookup("status").StringValue())
		require.Zero(mt, filter.Lookup("session_version", "$in", "0").Int64())
		require.Equal(mt, bson.TypeNull, filter.Lookup("session_version", "$in", "1").Type)
		require.Equal(mt, bson.TypeNull, filter.Lookup("$or", "0", "expires_at").Type)
		require.Equal(mt, bson.TypeDateTime, filter.Lookup("$or", "1", "expires_at", "$gt").Type)
	})
}
