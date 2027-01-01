package model

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/bson"
)

const (
	VulStatusAccepted      = "accepted"
	VulStatusDeferred      = "deferred"
	VulStatusFalsePositive = "false_positive"
)

// ApprovalRef identifies an external approval. Recording a reference does not
// grant permissions or replace the organization's approval process.
type RiskDisposition struct {
	Owner       string `bson:"owner,omitempty" json:"owner,omitempty"`
	Remark      string `bson:"remark,omitempty" json:"remark,omitempty"`
	ApprovalRef string `bson:"approval_ref,omitempty" json:"approvalRef,omitempty"`
	ReviewDate  string `bson:"review_date,omitempty" json:"reviewDate,omitempty"`
	Actor       string `bson:"actor,omitempty" json:"actor,omitempty"`
}

func reviewDay(now time.Time) string {
	return now.In(time.FixedZone("Asia/Shanghai", 8*3600)).Format(time.DateOnly)
}

func (d *RiskDisposition) Validate(status string, now time.Time) error {
	for _, field := range []*string{&d.Owner, &d.ApprovalRef, &d.Remark, &d.ReviewDate} {
		*field = strings.TrimSpace(*field)
		if utf8.RuneCountInString(*field) > 1000 {
			return errors.New("处置信息过长")
		}
	}
	switch status {
	case VulStatusAccepted, VulStatusDeferred:
		if d.Owner == "" || d.Remark == "" {
			return errors.New("请填写处置责任人和依据")
		}
		if _, err := time.Parse(time.DateOnly, d.ReviewDate); err != nil || d.ReviewDate <= reviewDay(now) {
			return errors.New("复核日期必须晚于上海当天")
		}
		if status == VulStatusAccepted && d.ApprovalRef == "" {
			return errors.New("请登记风险接受审批凭据")
		}
		if status != VulStatusAccepted {
			d.ApprovalRef = ""
		}
	case VulStatusFalsePositive, VulStatusOpen, VulStatusFixed, VulStatusIgnored:
		if status == VulStatusFalsePositive && d.Remark == "" {
			return errors.New("请填写误报依据")
		}
		d.ApprovalRef, d.Owner, d.ReviewDate = "", "", ""
	default:
		return errors.New("无效处置状态")
	}
	return nil
}

// On the review date the record returns to the open list without a scheduled
// job. The previous decision remains visible until someone reviews it.
func EffectiveVulStatus(v *Vul, now time.Time) string {
	switch v.Status {
	case VulStatusFixed, VulStatusIgnored, VulStatusFalsePositive:
		return v.Status
	case VulStatusDeferred, VulStatusAccepted:
		d := v.Disposition
		if d != nil && d.Owner != "" && d.Remark != "" && d.ReviewDate > reviewDay(now) && (v.Status != VulStatusAccepted || d.ApprovalRef != "") {
			return v.Status
		}
	}
	return VulStatusOpen
}

// EffectiveVulStatusExpr mirrors the API's date and approval rules in MongoDB.
func EffectiveVulStatusExpr(now time.Time) bson.M {
	branches := bson.A{
		bson.M{"case": bson.M{"$in": bson.A{"$status", bson.A{VulStatusFixed, VulStatusIgnored, VulStatusFalsePositive}}}, "then": "$status"},
		bson.M{"case": bson.M{"$and": bson.A{
			bson.M{"$in": bson.A{"$status", bson.A{VulStatusDeferred, VulStatusAccepted}}},
			bson.M{"$gt": bson.A{"$disposition.review_date", reviewDay(now)}},
			bson.M{"$gt": bson.A{"$disposition.owner", ""}},
			bson.M{"$gt": bson.A{"$disposition.remark", ""}},
			bson.M{"$or": bson.A{bson.M{"$eq": bson.A{"$status", VulStatusDeferred}}, bson.M{"$gt": bson.A{"$disposition.approval_ref", ""}}}},
		}}, "then": "$status"},
	}
	return bson.M{"$switch": bson.M{"branches": branches, "default": VulStatusOpen}}
}

func (m *VulModel) RecordDisposition(ctx context.Context, ids []string, status string, d RiskDisposition, now time.Time) (int64, error) {
	if err := d.Validate(status, now); err != nil {
		return 0, err
	}
	oids, err := ParseRecordIDs(ids)
	if err != nil {
		return 0, err
	}
	filter := bson.M{"_id": bson.M{"$in": oids}, "status": bson.M{"$ne": status}}
	if status == VulStatusAccepted || status == VulStatusDeferred || status == VulStatusFalsePositive {
		delete(filter, "status")
		filter["$or"] = bson.A{bson.M{"status": bson.M{"$ne": status}}, bson.M{"disposition": bson.M{"$ne": d}}}
	}
	source := ""
	if status == VulStatusFixed {
		source = VulFixSourceManual
	}
	update := resolutionUpdate(status, source, now)
	update["$set"].(bson.M)["disposition"] = d
	delete(update["$unset"].(bson.M), "disposition")
	if len(update["$unset"].(bson.M)) == 0 {
		delete(update, "$unset")
	}
	update["$push"].(bson.M)["resolution_events"].(bson.M)["decision"] = d
	result, err := m.coll.UpdateMany(ctx, filter, update)
	if err != nil {
		return 0, err
	}
	return result.ModifiedCount, nil
}
