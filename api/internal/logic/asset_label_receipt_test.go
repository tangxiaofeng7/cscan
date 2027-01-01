package logic

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestAssetLabelHistoryReplayMongo(t *testing.T) {
	for _, tc := range []struct {
		action string
		want   []string
		value  string
	}{
		{"add", []string{"old", "new"}, "new, old"},
		{"remove", []string{}, ""},
		{"replace", []string{"next"}, "next"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			ctx := t.Context()
			s := newTestSvcCtxDB(t)
			row := &model.Asset{Host: "ledger.invalid", Labels: []string{"old"}, Title: "original", OrgId: "initial"}
			require.NoError(t, s.GetAssetModel().Insert(ctx, row))
			id := row.Id.Hex()
			key := bson.M{"_id": row.Id}
			assets := s.MongoDB.Collection("asset")
			history := s.MongoDB.Collection("asset_history")
			require.NoError(t, s.MongoDB.CreateCollection(ctx, "asset_history",
				options.CreateCollection().SetValidator(bson.M{"blocked": true})))
			mutate := func() (*types.BaseResp, error) {
				switch tc.action {
				case "add":
					return NewAssetAddLabelLogic(ctx, s).AssetAddLabel(&types.AssetAddLabelReq{Id: id, Label: "new"})
				case "remove":
					return NewAssetRemoveLabelLogic(ctx, s).AssetRemoveLabel(&types.AssetRemoveLabelReq{Id: id, Label: "old"})
				default:
					return NewAssetUpdateLabelsLogic(ctx, s).AssetUpdateLabels(&types.AssetUpdateLabelsReq{Id: id, Labels: tc.want})
				}
			}

			res, err := mutate()
			require.NoError(t, err)
			require.NotZero(t, res.Code)
			require.Contains(t, res.Msg, "历史")
			var stored struct {
				Labels  []string            `bson:"labels"`
				Pending *model.AssetHistory `bson:"pending_manual"`
			}
			require.NoError(t, assets.FindOne(ctx, key).Decode(&stored))
			require.Equal(t, tc.want, stored.Labels)
			require.NotNil(t, stored.Pending)
			receipt := stored.Pending
			require.False(t, receipt.Id.IsZero())
			require.Equal(t, id, receipt.AssetId)
			require.Equal(t, []string{"old"}, receipt.Labels)
			require.Equal(t, []model.FieldChange{{Field: "labels", OldValue: "old", NewValue: tc.value}}, receipt.Changes)

			// Neither an identical request nor a different edit may hide or
			// replace the first event while the history store rejects writes.
			before, err := assets.FindOne(ctx, key).Raw()
			require.NoError(t, err)
			res, err = mutate()
			require.NoError(t, err)
			require.NotZero(t, res.Code)
			res, err = NewAssetAddLabelLogic(ctx, s).AssetAddLabel(&types.AssetAddLabelReq{Id: id, Label: "later"})
			require.NoError(t, err)
			require.NotZero(t, res.Code)
			after, err := assets.FindOne(ctx, key).Raw()
			require.NoError(t, err)
			require.Equal(t, before, after)

			_, err = assets.UpdateOne(ctx, key, bson.M{"$set": bson.M{"org_id": "changed", "title": "later"}})
			require.NoError(t, err)
			require.NoError(t, s.MongoDB.RunCommand(ctx, bson.D{
				{Key: "collMod", Value: "asset_history"}, {Key: "validator", Value: bson.M{}},
			}).Err())
			if tc.action == "replace" {
				// The write reached history but its acknowledgement was lost.
				_, err = history.InsertOne(ctx, receipt)
				require.NoError(t, err)
			}
			var wg sync.WaitGroup
			for range 6 {
				wg.Go(func() {
					reply, err := mutate()
					if err != nil || reply == nil || reply.Code != 0 {
						t.Errorf("repair failed: %v %v", reply, err)
					}
				})
			}
			wg.Wait()
			res, err = mutate()
			require.NoError(t, err)
			require.Zero(t, res.Code)
			require.NoError(t, assets.FindOne(ctx, bson.M{
				"_id": row.Id, "pending_manual": bson.M{"$exists": false}, "org_id": "changed", "labels": tc.want,
			}).Err())
			var saved model.AssetHistory
			require.NoError(t, history.FindOne(ctx, bson.M{"_id": receipt.Id}).Decode(&saved))
			require.Equal(t, *receipt, saved)
			require.Equal(t, "initial", saved.OrgId)
			require.Equal(t, "original", saved.Title)
			count, err := history.CountDocuments(ctx, bson.M{})
			require.NoError(t, err)
			require.EqualValues(t, 1, count)
		})
	}
}

func TestAssetLabelInvalidReceiptMongo(t *testing.T) {
	for _, problem := range []string{"missing-id", "different-asset", "conflicting-history", "different-target"} {
		t.Run(problem, func(t *testing.T) {
			s := newTestSvcCtxDB(t)
			ctx := t.Context()
			row := &model.Asset{Id: primitive.NewObjectID(), Labels: []string{"stable"}}
			receipt := model.SnapshotFromAsset(row, "", time.Now(), nil)
			receipt.Id = primitive.NewObjectID()
			history := s.MongoDB.Collection("asset_history")
			var want int64
			switch problem {
			case "missing-id":
				receipt.Id = primitive.NilObjectID
			case "different-asset":
				receipt.AssetId = primitive.NewObjectID().Hex()
			case "different-target":
				receipt.Host = "original.invalid"
				receipt.ManualTarget = &model.ManualTargetUpdate{Host: "other.invalid"}
			case "conflicting-history":
				other := *receipt
				other.Title = "different"
				_, err := history.InsertOne(ctx, &other)
				require.NoError(t, err)
				want = 1
			}
			doc := bson.M{"_id": row.Id, "labels": row.Labels, "pending_manual": receipt}
			_, err := s.MongoDB.Collection("asset").InsertOne(ctx, doc)
			require.NoError(t, err)
			reply, err := NewAssetAddLabelLogic(ctx, s).AssetAddLabel(&types.AssetAddLabelReq{Id: row.Id.Hex(), Label: "stable"})
			require.NoError(t, err)
			require.NotZero(t, reply.Code)
			require.NoError(t, s.MongoDB.Collection("asset").FindOne(ctx, doc).Err())
			n, err := history.CountDocuments(ctx, bson.M{})
			require.NoError(t, err)
			require.Equal(t, want, n)
		})
	}
}

func TestAssetLabelHistoryOrderingMongo(t *testing.T) {
	ctx := t.Context()
	s := newTestSvcCtxDB(t)
	assets := s.GetAssetModel()
	history := s.GetAssetHistoryModel()
	row := &model.Asset{Host: "order.invalid"}
	require.NoError(t, assets.Insert(ctx, row))
	event := func(doc *model.Asset, old, next string) *model.AssetHistory {
		h := model.SnapshotFromAsset(doc, "", time.Now(), []model.FieldChange{
			{Field: "labels", OldValue: old, NewValue: next},
		})
		h.Id = primitive.NewObjectID()
		return h
	}
	first := event(row, "", "A")
	ok, err := assets.ReplaceLabelsIfCurrent(ctx, row, []string{"A"}, first)
	require.NoError(t, err)
	require.True(t, ok)
	saved, err := assets.FindById(ctx, row.Id.Hex())
	require.NoError(t, err)
	require.NotNil(t, saved.PendingManual)
	raw, err := json.Marshal(saved)
	require.NoError(t, err)
	require.NotContains(t, string(raw), first.Id.Hex())

	// Matching label values alone cannot authorize replacing a pending event.
	next := event(saved, "A", "B")
	ok, err = assets.ReplaceLabelsIfCurrent(ctx, saved, []string{"B"}, next)
	require.NoError(t, err)
	require.False(t, ok)
	require.NoError(t, history.EnsureManualHistory(ctx, saved))
	altered := *saved
	changed := *saved.PendingManual
	changed.Title = "different"
	altered.PendingManual = &changed
	require.Error(t, assets.CompleteManual(ctx, &altered))
	require.NoError(t, assets.CompleteManual(ctx, saved))
	require.NoError(t, assets.CompleteManual(ctx, saved))

	ok, err = assets.ReplaceLabelsIfCurrent(ctx, saved, []string{"B"}, next)
	require.NoError(t, err)
	require.True(t, ok)
	// A delayed duplicate acknowledgement must leave the successor intact.
	require.NoError(t, assets.CompleteManual(ctx, saved))
	current, err := assets.FindById(ctx, row.Id.Hex())
	require.NoError(t, err)
	require.NotNil(t, current.PendingManual)
	require.Equal(t, next.Id, current.PendingManual.Id)
	require.Equal(t, []string{"B"}, current.Labels)
	require.NoError(t, history.EnsureManualHistory(ctx, current))
	require.NoError(t, assets.CompleteManual(ctx, current))
	events, err := history.FindByAssetId(ctx, row.Id.Hex(), 0)
	require.NoError(t, err)
	require.Len(t, events, 2)
}
