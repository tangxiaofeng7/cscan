package asset

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func readHistoryForTest(t *testing.T, db *mongo.Database, req registrationPage) registrationHistory {
	t.Helper()
	body, err := json.Marshal(req)
	require.NoError(t, err)
	w := httptest.NewRecorder()
	RegistrationHistoryHandler(&svc.ServiceContext{MongoDB: db})(w, httptest.NewRequest("POST", "/", bytes.NewReader(body)))
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	require.NotContains(t, w.Body.String(), "internal-")
	var page registrationHistory
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &page))
	return page
}

func TestRegistrationHistoryErrors(t *testing.T) {
	const id = "domain:fixture.invalid"
	for _, req := range []registrationPage{{id, 0, 1}, {id, 1, 51}, {id, 1000001, 1}, {"invalid", 1, 10}} {
		require.Equal(t, 400, readHistoryForTest(t, nil, req).Code)
	}
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("unavailable distinct from not found", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "internal-error"}), mtest.CreateCursorResponse(0, "test.asset_target_meta", mtest.FirstBatch))
		req := registrationPage{id, 1, 10}
		require.Equal(mt, 503, readHistoryForTest(mt.T, mt.DB, req).Code)
		require.Equal(mt, 404, readHistoryForTest(mt.T, mt.DB, req).Code)
	})
}

func TestRegistrationHistoryFields(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("new fields and legacy change reasons coexist without disclosing unrelated data", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.asset_target_meta", mtest.FirstBatch,
			bson.D{{Key: "total", Value: 2}, {Key: "list", Value: bson.A{
				bson.M{"actor_name": "Editor", "actor_id": "internal-id", "revision": 2, "reason": "更新资产登记",
					"before": bson.M{"asset_affiliation": "研发部", "network": "internal-network"},
					"after":  bson.M{"asset_affiliation": "财务部", "responsible_person": "李四"}},
				bson.M{"revision": 1, "reason": "原始记录", "after": bson.M{"evidence": "internal-evidence"}},
			}}}))
		got := readHistoryForTest(mt.T, mt.DB, registrationPage{"domain:fixture.invalid", 1, 10})
		require.Len(mt, got.List, 2)
		require.Equal(mt, "Editor", got.List[0].ActorName)
		require.Equal(mt, "研发部", got.List[0].Before.AssetAffiliation)
		require.Equal(mt, model.InventoryRegistration{AssetAffiliation: "财务部", ResponsiblePerson: "李四"}, got.List[0].After)
		require.Equal(mt, "原始记录", got.List[1].Reason)
		require.Empty(mt, got.List[1].After)
	})
}

func TestRegistrationHistoryMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://"+net.JoinHostPort("127.0.0.1", port)).SetDirect(true))
	require.NoError(t, err)
	db := client.Database("cscan_test_history_" + primitive.NewObjectID().Hex())
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		dropErr := db.Drop(cleanup)
		closeErr := client.Disconnect(cleanup)
		require.NoError(t, dropErr)
		require.NoError(t, closeErr)
	}()
	const id = "domain:fixture.invalid"
	_, err = db.Collection("asset_target_meta").InsertOne(ctx, bson.M{"_id": id, "memo": "internal-memo"})
	require.NoError(t, err)
	page := func(number int) registrationHistory {
		got := readHistoryForTest(t, db, registrationPage{id, number, 2})
		require.Zero(t, got.Code)
		require.NotNil(t, got.List)
		return got
	}
	require.Empty(t, page(1).List)
	meta := model.NewAssetTargetMetaModel(db)
	for i := range 3 {
		change := model.RegistrationChange{ActorID: "internal-user", ActorName: "Editor", Reason: "$reason" + strconv.Itoa(i), After: model.InventoryRegistration{AssetAffiliation: "team" + strconv.Itoa(i)}}
		require.NoError(t, meta.SaveRegistration(ctx, id, int64(i), change))
	}
	first, last := page(1), page(2)
	require.Equal(t, 3, first.Total)
	require.Equal(t, 3, last.Total)
	require.Len(t, first.List, 2)
	require.Len(t, last.List, 1)
	for i, event := range append(first.List, last.List...) {
		require.Equal(t, int64(3-i), event.Revision)
		require.Equal(t, "Editor", event.ActorName)
		require.Equal(t, "$reason"+strconv.Itoa(2-i), event.Reason)
		require.False(t, event.At.IsZero())
		require.Equal(t, "team"+strconv.Itoa(2-i), event.After.AssetAffiliation)
		if i == 2 {
			require.Nil(t, event.Before)
		} else {
			require.NotNil(t, event.Before)
			require.Equal(t, "team"+strconv.Itoa(1-i), event.Before.AssetAffiliation)
		}
	}
	require.Empty(t, page(3).List)
}
