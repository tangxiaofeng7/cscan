package logic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"

	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// 核对值绑定操作范围和有序的集合 ID。预览仅流式计算，确认时才保留准许清理的 ID。
type inventoryReview struct {
	digest         hash.Hash
	ids            map[string][]primitive.ObjectID
	retainedEvents int64
	pendingHistory bool
}

func newInventoryReview(scope string) *inventoryReview {
	h := sha256.New()
	h.Write([]byte(scope))
	return &inventoryReview{digest: h, ids: map[string][]primitive.ObjectID{}}
}

func (r *inventoryReview) previewID() string {
	return hex.EncodeToString(r.digest.Sum(nil))
}

// 每个分组单独计算再合并，防止相同 ID 在不同集合或在保留与清理范围之间移动。
func (r *inventoryReview) read(ctx context.Context, coll *mongo.Collection, filter bson.M, retain bool) (int64, error) {
	fields := bson.M{"_id": 1}
	if coll.Name() == "asset" {
		// Only read a boolean, not the contents of historical records.
		fields["historyReady"] = assetHistoryReady()
	}
	if coll.Name() == "vul" {
		fields["resolution_events.status"] = 1
	}
	opts := options.Find().SetProjection(fields).SetSort(bson.D{{Key: "_id", Value: 1}}).SetBatchSize(1000)
	r.retainedEvents = 0
	r.pendingHistory = false
	cur, err := coll.Find(ctx, filter, opts)
	if err != nil {
		return 0, err
	}
	defer cur.Close(ctx)
	h := sha256.New()
	h.Write([]byte(coll.Name()))
	var count int64
	var ids []primitive.ObjectID
	for cur.Next(ctx) {
		id, ok := cur.Current.Lookup("_id").ObjectIDOK()
		if !ok || id.IsZero() {
			return 0, errors.New("invalid inventory id")
		}
		h.Write(id[:])
		if coll.Name() == "asset" {
			ready, ok := cur.Current.Lookup("historyReady").BooleanOK()
			if !ok {
				return 0, errors.New("missing asset history state")
			}
			r.pendingHistory = r.pendingHistory || !ready
		}
		if coll.Name() == "vul" {
			raw := cur.Current.Lookup("resolution_events")
			if array, ok := raw.ArrayOK(); ok {
				events, err := array.Values()
				if err != nil {
					return 0, err
				}
				r.retainedEvents += int64(len(events))
				h.Write(raw.Value)
			}
		}
		count++
		if retain {
			ids = append(ids, id)
		}
	}
	if err := cur.Err(); err != nil {
		return 0, err
	}
	if retain {
		r.ids[coll.Name()] = ids
	}
	r.digest.Write(h.Sum(nil))
	return count, nil
}

var errInventoryChanged = errors.New("inventory changed")

// 每批仍需匹配原始范围。预览完成后新增的 ID 不在清理名单内。
func (r *inventoryReview) remove(ctx context.Context, coll *mongo.Collection, filter bson.M) (int64, error) {
	ids, ok := r.ids[coll.Name()]
	if !ok {
		return 0, errInventoryChanged
	}
	var deleted int64
	for len(ids) > 0 {
		size := min(len(ids), 1000)
		remaining := bson.M{"$and": bson.A{filter, bson.M{"_id": bson.M{"$in": ids[:size]}}}}
		if coll.Name() == "asset" {
			remaining["$expr"] = assetHistoryReady()
		}
		var removed int64
		var err error
		if coll.Name() == "vul" {
			removed, err = model.DeleteVulsKeepingEvents(ctx, coll, remaining)
		} else {
			var res *mongo.DeleteResult
			res, err = coll.DeleteMany(ctx, remaining)
			if res != nil {
				removed = res.DeletedCount
			}
		}
		deleted += removed
		if err != nil {
			return deleted, err
		}
		if removed != int64(size) {
			return deleted, errInventoryChanged
		}
		ids = ids[size:]
	}
	return deleted, nil
}
