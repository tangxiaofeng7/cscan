package logic

import (
	"context"
	"sync"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestUserApprovalConflictMongo(t *testing.T) {
	ctx := managementFixtureContext(t)
	db := testdb.Open(t)
	users := db.Collection(model.UserCollection)
	pending := &model.User{Id: primitive.NewObjectID(), Username: "review", Role: model.RoleUser, Status: "pending"}
	_, err := users.InsertOne(ctx, pending)
	require.NoError(t, err)

	// A different reviewer rejects the request after the pending check
	// but before the first reviewer's conditional write reaches MongoDB.
	var once sync.Once
	var winner bson.Raw
	var reviewErr error
	monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
		if e.CommandName != "update" || e.Command.Lookup("update").StringValue() != users.Name() {
			return
		}
		once.Do(func() {
			reviewErr = model.NewUserModel(db).UpdateAccount(ctx, pending, bson.M{"status": model.StatusDisable})
			if reviewErr == nil {
				winner, reviewErr = users.FindOne(ctx, bson.M{
					"_id": pending.Id, "status": model.StatusDisable, "session_version": 1,
				}).Raw()
			}
		})
	}}
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
	require.NoError(t, err)
	defer func() { require.NoError(t, client.Disconnect(ctx)) }()
	s := &svc.ServiceContext{UserModel: model.NewUserModel(client.Database(db.Name()))}
	result, err := NewUserApproveLogic(ctx, s).Approve(&types.UserApproveReq{
		Id: pending.Id.Hex(), Status: model.StatusEnable,
	})
	require.NoError(t, reviewErr)
	require.NotEmpty(t, winner, "concurrent review did not run")
	after, readErr := users.FindOne(ctx, bson.M{"_id": pending.Id}).Raw()
	require.NoError(t, readErr)
	require.Equal(t, winner, after)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Equal(t, 409, result.Code)
}

func TestUserApprovalRejectsZeroIDMongo(t *testing.T) {
	ctx := managementFixtureContext(t)
	db := testdb.Open(t)
	users := db.Collection(model.UserCollection)
	id := primitive.NilObjectID
	_, err := users.InsertOne(ctx, bson.M{
		"_id": id, "username": "legacy", "role": model.RoleUser, "status": "pending",
	})
	require.NoError(t, err)
	before, err := users.FindOne(ctx, bson.M{"_id": id}).Raw()
	require.NoError(t, err)
	s := &svc.ServiceContext{UserModel: model.NewUserModel(db)}
	result, err := NewUserApproveLogic(ctx, s).Approve(&types.UserApproveReq{
		Id: id.Hex(), Status: model.StatusDisable,
	})
	var problem *xerr.CodeError
	require.ErrorAs(t, err, &problem)
	require.Equal(t, xerr.ParamError, problem.Code)
	require.Nil(t, result)
	after, err := users.FindOne(ctx, bson.M{"_id": id}).Raw()
	require.NoError(t, err)
	require.Equal(t, before, after)
}
