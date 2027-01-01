package mcpbridge

import (
	"context"
	"time"

	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
)

type taskPage struct {
	taskInput
	paging
}

type certificatePage struct {
	savedRecordInput
	paging
}

type recordQuery struct {
	taskInput
	ID string `json:"recordId" jsonschema:"The ID from the matching list tool for this task."`
}

type validity struct {
	ID         string `json:"id"`
	NotBefore  string `json:"notBefore,omitempty"`
	NotAfter   string `json:"notAfter,omitempty"`
	SelfSigned bool   `json:"selfSigned"`
	Status     string `json:"status"`
}

var validityFields = bson.M{"not_before": 1, "not_after": 1, "is_self_signed": 1}

func validityAt(now time.Time) func(model.Cert) (validity, error) {
	return func(r model.Cert) (validity, error) {
		id, err := objectKey(r.Id)
		status := "valid"
		switch {
		case r.NotAfter.IsZero(), r.NotBefore.After(r.NotAfter):
			status = "unknown"
		case !r.NotAfter.After(now):
			status = "expired"
		case r.NotBefore.After(now):
			status = "notYetValid"
		case !r.NotAfter.After(now.AddDate(0, 0, 7)):
			status = "expiring"
		case r.NotBefore.IsZero():
			status = "unknown"
		}
		return validity{ID: id, NotBefore: iso(r.NotBefore), NotAfter: iso(r.NotAfter),
			SelfSigned: r.IsSelfSigned, Status: status}, err
	}
}

func (v taskRead) certificates(ctx context.Context, q certificatePage) (results[validity], error) {
	filter, err := v.savedRecordFilter(ctx, q.AssetID)
	if err != nil {
		return results[validity]{}, err
	}
	return readPage(ctx, v.db.Collection("cert"), v.savedRecords("task_id", filter), validityFields, q.paging, validityAt(time.Now().UTC()))
}

func (v taskRead) certificate(ctx context.Context, q recordQuery) (validity, error) {
	r, err := fetchRecord[model.Cert](ctx, v.db.Collection("cert"), v.records("task_id"), validityFields, q.ID)
	if err != nil {
		return validity{}, err
	}
	return validityAt(time.Now().UTC())(r)
}

type certificateAlerts struct {
	CheckedAt string `json:"checkedAt"`
	Expired   int64  `json:"expired"`
	Expiring  int64  `json:"expiringWithinSevenDays"`
	Total     int64  `json:"total"`
}

func (v taskRead) alerts(ctx context.Context, q savedRecordInput) (certificateAlerts, error) {
	filter, err := v.savedRecordFilter(ctx, q.AssetID)
	if err != nil {
		return certificateAlerts{}, err
	}
	now := time.Now().UTC()
	pipeline := bson.A{bson.M{"$match": v.savedRecords("task_id", filter)}}
	for _, stage := range model.CertificateAlertStages(now) {
		pipeline = append(pipeline, stage)
	}
	// The grouping key never leaves MongoDB.
	pipeline = append(pipeline, bson.M{"$facet": bson.M{"counts": bson.A{
		bson.M{"$group": bson.M{"_id": nil, "total": bson.M{"$sum": 1},
			"expired": sumIf(bson.M{"$lte": bson.A{"$not_after", now}})}},
	}}})
	r, err := one[struct{ Counts []certificateAlerts }](ctx, v.db.Collection("cert"), pipeline)
	if err != nil {
		return certificateAlerts{}, err
	}
	var out certificateAlerts
	if len(r.Counts) > 0 {
		out = r.Counts[0]
	}
	out.CheckedAt, out.Expiring = iso(now), out.Total-out.Expired
	return out, nil
}
