package model

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// The same partial unique index protects a concurrent manual registration
// and a full save. Existing legacy rows keep their original fields.
func (m *AssetModel) CreateInventoryRecord(ctx context.Context, doc *Asset) error {
	if err := m.ensureImportIndexes(ctx); err != nil {
		return err
	}
	now := time.Now()
	doc.Id, doc.Source, doc.IsNewAsset = primitive.NewObjectID(), "manual", true
	doc.CreateTime, doc.UpdateTime, doc.FirstSeenTime = now, now, now
	doc.Labels = mergeInventoryLabels(nil, doc.Labels)
	doc.PendingManual = SnapshotFromAsset(doc, "", now, nil)
	doc.PendingManual.Id = primitive.NewObjectID()
	doc.PendingManual.ManualTarget = &ManualTargetUpdate{Host: doc.Host, Labels: doc.Labels}
	insert := struct {
		Row    *Asset `bson:",inline"`
		Online bool   `bson:"online_import"`
	}{doc, false}
	filter := bson.M{"$or": bson.A{assetInsertFilter(doc), bson.M{"authority": doc.Authority}}}
	opts := options.Update().SetUpsert(true).SetCollation(&manualHostCollation)
	result, err := m.coll.UpdateOne(ctx, filter, bson.M{"$setOnInsert": insert}, opts)
	if mongo.IsDuplicateKeyError(err) || err == nil && result.UpsertedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

func mergeInventoryLabels(existing, added []string) []string {
	labels := slices.Clone(existing)
	seen := make(map[string]bool, len(existing)+len(added))
	for _, label := range existing {
		seen[label] = true
	}
	for _, label := range added {
		if !seen[label] {
			seen[label] = true
			labels = append(labels, label)
		}
	}
	return labels
}

// EditInventoryRecord edits only fields exposed by the manual form. The
// existing record's source, ownership and task references are never assigned.
func (m *AssetModel) EditInventoryRecord(ctx context.Context, before, patch *Asset, memoProvided bool) error {
	set := bson.M{}
	planned := *before
	if patch.Title != "" && patch.Title != before.Title {
		set["title"] = patch.Title
		planned.Title = patch.Title
	}
	if patch.Service != "" && patch.Service != before.Service {
		set["service"], set["is_http"] = patch.Service, patch.IsHTTP
		planned.Service = patch.Service
	}
	if memoProvided && patch.Memo != before.Memo {
		set["memo"] = patch.Memo
		planned.Memo = patch.Memo
	}
	update := bson.M{}
	planned.Labels = mergeInventoryLabels(before.Labels, patch.Labels)
	if len(planned.Labels) != len(before.Labels) {
		update["$addToSet"] = bson.M{"labels": bson.M{"$each": patch.Labels}}
	}
	if len(set) == 0 && len(update) == 0 {
		return nil
	}
	now := time.Now()
	history := SnapshotFromAsset(before, before.TaskId, now, inventoryChanges(before, &planned))
	history.Id = primitive.NewObjectID()
	history.ManualTarget = &ManualTargetUpdate{Host: patch.Host, Labels: patch.Labels}
	set["pending_manual"] = history
	set["update_time"], set["last_status_change_time"] = now, now
	update["$set"] = set

	// Match the exact pre-edit values before returning the persisted result
	// of this write. Label edits can happen without advancing update_time.
	filter := ManualHistoryReady()
	filter["_id"], filter["authority"], filter["labels"] = before.Id, before.Authority, before.Labels
	if !before.UpdateTime.IsZero() {
		filter["update_time"] = before.UpdateTime
	}
	for key, value := range map[string]string{
		"title": before.Title, "service": before.Service, "memo": before.Memo,
		"org_id": before.OrgId, "host": before.Host, "domain": before.Domain,
	} {
		if value == "" {
			filter[key] = bson.M{"$in": bson.A{nil, ""}}
		} else {
			filter[key] = value
		}
	}
	var after Asset
	opts := options.FindOneAndUpdate().SetReturnDocument(options.After).
		SetProjection(bson.M{"title": 1, "service": 1, "labels": 1, "memo": 1})
	if err := m.coll.FindOneAndUpdate(ctx, filter, update, opts).Decode(&after); err != nil {
		return err
	}
	if !slices.Equal(history.Changes, inventoryChanges(before, &after)) {
		return errInvalidManualReceipt
	}
	before.PendingManual = history
	return nil
}

func inventoryChanges(before, after *Asset) []FieldChange {
	var changes []FieldChange
	record := func(name, oldValue, newValue string, limit int) {
		if oldValue != newValue {
			changes = append(changes, FieldChange{Field: name,
				OldValue: truncateForChange(oldValue, limit), NewValue: truncateForChange(newValue, limit)})
		}
	}
	record("title", before.Title, after.Title, 200)
	record("service", before.Service, after.Service, 0)
	record("labels", sortedJoin(before.Labels), sortedJoin(after.Labels), 500)
	record("memo", before.Memo, after.Memo, 0)
	return changes
}
