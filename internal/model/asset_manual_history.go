package model

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

var errInvalidManualReceipt = errors.New("invalid manual asset history receipt")

type ManualTargetUpdate struct {
	Host   string   `bson:"host" json:"host"`
	Labels []string `bson:"labels,omitempty" json:"labels,omitempty"`
}

func validManualReceipt(doc *Asset, event *AssetHistory) bool {
	return doc != nil && !doc.Id.IsZero() && event != nil && !event.Id.IsZero() && event.AssetId == doc.Id.Hex()
}

// ManualHistoryReady guards the write itself, including when a concurrent
// writer has changed the receipt without changing the selected labels.
func ManualHistoryReady() bson.M {
	return bson.M{"$expr": bson.M{"$in": bson.A{bson.M{"$type": "$pending_manual"}, bson.A{"missing", "null"}}}}
}

// EnsureManualHistory replays the original snapshot and its stable ID. A
// duplicate is accepted only when the stored event matches the entire receipt.
func (m *AssetHistoryModel) EnsureManualHistory(ctx context.Context, doc *Asset) error {
	if doc == nil || !validManualReceipt(doc, doc.PendingManual) {
		return errInvalidManualReceipt
	}
	event := *doc.PendingManual
	target := event.ManualTarget
	if target != nil && (target.Host == "" || event.Host != "" && event.Host != target.Host) {
		return errInvalidManualReceipt
	}
	event.ManualTarget = nil
	if err := m.EnsureImportHistory(ctx, &event); err != nil || target == nil {
		return err
	}
	// A label request can finish a previous save. Only merge the labels
	// submitted with that save, using its original target binding.
	return NewAssetTargetMetaModel(m.coll.Database()).EnsureForAsset(ctx, target.Host, event.Domain, target.Labels)
}

// CompleteManual is called only after confirming the corresponding history.
// Never clear a newer receipt, even if another request already finished ours.
func (m *AssetModel) CompleteManual(ctx context.Context, doc *Asset) error {
	if doc == nil || !validManualReceipt(doc, doc.PendingManual) {
		return errInvalidManualReceipt
	}
	filter := bson.M{"_id": doc.Id, "$expr": bson.M{"$eq": bson.A{
		"$pending_manual", bson.M{"$literal": doc.PendingManual},
	}}}
	result, err := m.coll.UpdateOne(ctx, filter, bson.M{"$unset": bson.M{"pending_manual": ""}})
	if err != nil || result.MatchedCount == 1 {
		return err
	}
	// With guarded writers, a different valid event can only follow a
	// completed one. A changed payload under the same ID remains a conflict.
	return m.coll.FindOne(ctx, bson.M{"_id": doc.Id, "$or": bson.A{
		ManualHistoryReady(),
		bson.M{
			"pending_manual.assetId": doc.Id.Hex(),
			"pending_manual._id":     bson.M{"$type": "objectId", "$nin": bson.A{primitive.NilObjectID, doc.PendingManual.Id}},
		},
	}}).Err()
}
