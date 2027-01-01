package mcpbridge

import (
	"context"
	"time"

	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

type remediationSummary struct {
	Total         int64 `json:"total"`
	Open          int64 `json:"open"`
	Fixed         int64 `json:"fixed"`
	Ignored       int64 `json:"ignored"`
	FalsePositive int64 `bson:"falsePositive" json:"falsePositive"`
	Accepted      int64 `json:"accepted"`
	Deferred      int64 `json:"deferred"`
	Unknown       int64 `json:"unknown"`
}

func (v taskRead) remediation(ctx context.Context, _ taskInput) (remediationSummary, error) {
	count := func(status string) bson.M { return sumIf(equals("status", status)) }
	data, err := one[struct{ Counts []remediationSummary }](ctx, v.db.Collection("vul"), bson.A{
		bson.M{"$match": v.records("task_id")},
		bson.M{"$project": bson.M{"status": model.EffectiveVulStatusExpr(time.Now())}},
		bson.M{"$facet": bson.M{"counts": bson.A{bson.M{"$group": bson.M{
			"_id": nil, "total": bson.M{"$sum": 1},
			"open": count(model.VulStatusOpen), "fixed": count(model.VulStatusFixed),
			"ignored": count(model.VulStatusIgnored), "falsePositive": count(model.VulStatusFalsePositive),
			"accepted": count(model.VulStatusAccepted), "deferred": count(model.VulStatusDeferred),
		}}}}},
	})
	if err != nil || len(data.Counts) == 0 {
		return remediationSummary{}, err
	}
	out := data.Counts[0]
	out.Unknown = out.Total - out.Open - out.Fixed - out.Ignored - out.FalsePositive - out.Accepted - out.Deferred
	return out, nil
}

type storedState struct {
	ID      primitive.ObjectID `bson:"_id"`
	Status  string             `bson:"status"`
	Fixed   time.Time          `bson:"fixed_at"`
	Updated time.Time          `bson:"update_time"`
}

type recordState struct {
	ID        string `json:"id"`
	Status    string `json:"status"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	FixedAt   string `json:"fixedAt,omitempty"`
}

func remediationFields() bson.M {
	// Accepted and deferred decisions can expire without a database write.
	return bson.M{"status": model.EffectiveVulStatusExpr(time.Now()), "fixed_at": 1, "update_time": 1}
}

func remediationRow(r storedState) (recordState, error) {
	id, err := objectKey(r.ID)
	out := recordState{ID: id, Status: r.Status, UpdatedAt: iso(r.Updated)}
	if out.Status == model.VulStatusFixed {
		out.FixedAt = iso(r.Fixed)
	}
	return out, err
}

func (v taskRead) remedies(ctx context.Context, q taskPage) (results[recordState], error) {
	return readPage(ctx, v.db.Collection("vul"), v.records("task_id"), remediationFields(), q.paging, remediationRow)
}

func (v taskRead) remedy(ctx context.Context, q recordQuery) (recordState, error) {
	row, err := fetchRecord[storedState](ctx, v.db.Collection("vul"), v.records("task_id"), remediationFields(), q.ID)
	if err != nil {
		return recordState{}, err
	}
	return remediationRow(row)
}

type recordCoverage struct {
	Remediation int64 `json:"remediation"`
	Directory   int64 `json:"directory"`
	Script      int64 `json:"script"`
}

func (v taskRead) coverage(ctx context.Context, q savedRecordInput) (recordCoverage, error) {
	filter, err := v.savedRecordFilter(ctx, q.AssetID)
	if err != nil {
		return recordCoverage{}, err
	}
	var out recordCoverage
	for _, src := range []struct {
		coll  string
		key   string
		value *int64
	}{
		{"vul", "task_id", &out.Remediation}, {"dirscan_result", "main_task_id", &out.Directory},
		{"jsfinder", "main_task_id", &out.Script},
	} {
		n, err := v.db.Collection(src.coll).CountDocuments(ctx, v.savedRecords(src.key, filter))
		if err != nil {
			return recordCoverage{}, unavailable
		}
		*src.value = n
	}
	return out, nil
}

type reviewQuery struct {
	taskPage
	Kind string `json:"kind" jsonschema:"Saved record type: directory or script."`
}

type reviewDetailQuery struct {
	recordQuery
	Kind string `json:"kind" jsonschema:"Use the same kind as list_review_records: directory or script."`
}

func (v taskRead) reviewQueue(kind string) (*mongo.Collection, error) {
	switch kind {
	case "directory":
		return v.db.Collection("dirscan_result"), nil
	case "script":
		return v.db.Collection("jsfinder"), nil
	}
	return nil, denied
}

var reviewFields = bson.M{"update_time": 1}

func reviewRow(r storedState) (recordState, error) {
	id, err := objectKey(r.ID)
	// Retain the legacy response shape without assigning a review state.
	return recordState{ID: id, Status: "unknown", UpdatedAt: iso(r.Updated)}, err
}

func (v taskRead) reviews(ctx context.Context, q reviewQuery) (results[recordState], error) {
	c, err := v.reviewQueue(q.Kind)
	if err != nil {
		return results[recordState]{}, err
	}
	return readPage(ctx, c, v.records("main_task_id"), reviewFields, q.paging, reviewRow)
}

func (v taskRead) review(ctx context.Context, q reviewDetailQuery) (recordState, error) {
	c, err := v.reviewQueue(q.Kind)
	if err != nil {
		return recordState{}, err
	}
	row, err := fetchRecord[storedState](ctx, c, v.records("main_task_id"), reviewFields, q.ID)
	if err != nil {
		return recordState{}, err
	}
	return reviewRow(row)
}
