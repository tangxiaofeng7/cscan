package logic

import (
	"context"
	"maps"
	"sync/atomic"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/event"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestInventoryGroupTypeDriftMongo(t *testing.T) {
	const ip = "192.0.2.17"
	for _, tc := range []struct {
		field, selected, other string
	}{
		{"host", ip, "192.0.2.18"},
		{"ip.ipv4.0.ip", ip, "192.0.2.18"},
		{"icon_hash", "reviewed", "unrelated"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			ctx := t.Context()
			s := newTestSvcCtxDB(t)
			assets := s.MongoDB.Collection("asset")
			id, second := primitive.NewObjectID(), primitive.NewObjectID()
			row := bson.M{"_id": id, "host": "group.invalid"}
			if tc.field == "ip.ipv4.0.ip" {
				row["ip"] = bson.M{"ipv4": bson.A{bson.M{"ip": tc.selected}}}
			} else {
				row[tc.field] = tc.selected
			}
			stable := maps.Clone(row)
			stable["_id"] = second
			_, err := assets.InsertMany(ctx, []any{row, stable})
			require.NoError(t, err)

			// Keep the selected value inside the array. A simple MongoDB
			// membership check would still match this changed record.
			var changed atomic.Bool
			var latest bson.Raw
			var editErr error
			monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
				if e.CommandName != "delete" || e.Command.Lookup("delete").StringValue() != assets.Name() || !changed.CompareAndSwap(false, true) {
					return
				}
				update := bson.M{"$set": bson.M{tc.field: bson.A{tc.selected, tc.other}}}
				latest, editErr = assets.FindOneAndUpdate(ctx, bson.M{"_id": id}, update,
					options.FindOneAndUpdate().SetReturnDocument(options.After)).Raw()
			}}
			client, err := mongo.Connect(ctx, options.Client().ApplyURI(testdb.URI(t)).SetMonitor(monitor))
			require.NoError(t, err)
			defer func() { require.NoError(t, client.Disconnect(ctx)) }()
			writer := &svc.ServiceContext{MongoDB: client.Database(s.MongoDB.Name()), QueryCache: s.QueryCache}
			var result *types.BaseResp
			if tc.field == "icon_hash" {
				result, err = NewIconListLogic(ctx, writer).IconBatchDelete(&types.IconBatchDeleteReq{Ids: []string{tc.selected}})
			} else {
				result, err = NewIPLogic(ctx, writer).IPDelete(&types.IPDeleteReq{IP: tc.selected})
			}
			require.NoError(t, err)
			require.True(t, changed.Load(), "expected an eligible record at delete time")
			require.NoError(t, editErr)
			require.Equal(t, 409, result.Code)
			require.Contains(t, result.Msg, "实际删除 1 条")
			require.ErrorIs(t, assets.FindOne(ctx, bson.M{"_id": second}).Err(), mongo.ErrNoDocuments)
			after, err := assets.FindOne(ctx, bson.M{"_id": id}).Raw()
			require.NoError(t, err)
			require.Equal(t, latest, after)
			count, err := assets.CountDocuments(ctx, bson.M{})
			require.NoError(t, err)
			require.EqualValues(t, 1, count)
		})
	}
}
