package model

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const retainedDecisions = "risk_resolution_history"

// Keep only the administrative trail. A deleted risk must not leave copies of
// the URL, host, response, evidence or user-entered free text in the ledger.
type retainedEvent struct {
	Status   string    `bson:"status"`
	At       time.Time `bson:"at"`
	Decision struct {
		Actor string `bson:"actor,omitempty"`
	} `bson:"decision,omitempty"`
}

var ErrRiskHistoryChanged = errors.New("risk history changed during cleanup")

// Write the minimal history before removing the current row. An interrupted
// copy is safe to retry. An appended decision invalidates the delete condition.
func DeleteVulsKeepingEvents(ctx context.Context, coll *mongo.Collection, filter bson.M) (int64, error) {
	if coll.Name() != "vul" || len(filter) == 0 {
		return 0, errors.New("missing risk cleanup scope")
	}
	ledger := coll.Database().Collection(retainedDecisions)
	cur, err := coll.Find(ctx, filter, options.Find().SetProjection(bson.M{"resolution_events.status": 1, "resolution_events.at": 1, "resolution_events.decision.actor": 1}).SetBatchSize(250))
	if err != nil {
		return 0, err
	}
	defer cur.Close(ctx)
	var deleted int64
	writes := make([]mongo.WriteModel, 0, 250)
	flush := func() error {
		if len(writes) == 0 {
			return nil
		}
		result, err := coll.BulkWrite(ctx, writes)
		if result != nil {
			deleted += result.DeletedCount
		}
		if err != nil {
			return err
		}
		if result.DeletedCount != int64(len(writes)) {
			return ErrRiskHistoryChanged
		}
		writes = writes[:0]
		return nil
	}
	for cur.Next(ctx) {
		var row struct {
			ID     primitive.ObjectID `bson:"_id"`
			Events []retainedEvent    `bson:"resolution_events"`
		}
		if err := cur.Decode(&row); err != nil {
			return deleted, err
		}
		if row.ID.IsZero() {
			return deleted, ErrRiskHistoryChanged
		}
		n := len(row.Events)
		if n > 0 {
			// The unique ID also prevents a stale writer replacing a newer copy.
			_, err = ledger.UpdateOne(ctx, bson.M{"_id": row.ID, "count": bson.M{"$lte": n}},
				bson.M{"$set": bson.M{"count": n, "resolution_events": row.Events}}, options.Update().SetUpsert(true))
			if err != nil {
				return deleted, err
			}
		}
		size := bson.M{"$size": bson.M{"$ifNull": bson.A{"$resolution_events", bson.A{}}}}
		guard := bson.M{"_id": row.ID, "$expr": bson.M{"$eq": bson.A{size, n}}}
		writes = append(writes, mongo.NewDeleteOneModel().SetFilter(bson.M{"$and": bson.A{guard, filter}}))
		if len(writes) == cap(writes) {
			if err = flush(); err != nil {
				return deleted, err
			}
		}
	}
	if err := cur.Err(); err != nil {
		return deleted, err
	}
	err = flush()
	return deleted, err
}

// Only use a retained copy after its live document has gone. An interrupted
// delete therefore never doubles a count. History does not enter current KPIs.
func withRetainedDecisions(p mongo.Pipeline) mongo.Pipeline {
	history := bson.A{
		bson.M{"$lookup": bson.M{"from": "vul", "localField": "_id", "foreignField": "_id",
			"pipeline": bson.A{bson.M{"$project": bson.M{"_id": 1}}}, "as": "live"}},
		bson.M{"$match": bson.M{"live.0": bson.M{"$exists": false}}},
		bson.M{"$project": bson.M{"resolution_events": 1, "history_only": bson.M{"$literal": true}}},
	}
	return append(mongo.Pipeline{{{Key: "$unionWith", Value: bson.M{"coll": retainedDecisions, "pipeline": history}}}}, p...)
}
