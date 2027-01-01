package model

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func NormalizeVulSeverity(value string) string {
	switch normalized := strings.ToLower(strings.TrimSpace(value)); normalized {
	case "critical", "high", "medium", "low", "info":
		return normalized
	default:
		return "unknown"
	}
}

// FindForReport reads the screenshot with its original record. The normal
// inventory projection intentionally omits it. Do not load HTTP bodies.
func (m *AssetModel) FindForReport(ctx context.Context, filter bson.M) ([]Asset, error) {
	fields := reportAssetFields()
	fields["source"], fields["business_task_id"] = 1, 1
	return m.findPagedWithProjection(ctx, filter, 0, 0, fields)
}

func reportAssetFields() bson.M {
	return bson.M{
		"authority": 1, "host": 1, "port": 1, "service": 1, "title": 1, "app": 1,
		"status": 1, "server": 1, "icon_hash": 1, "screenshot": 1, "create_time": 1,
	}
}

// Match the dashboard's first_seen_time with create_time as the fallback.
// Each inventory document counts once, including manually added records.
func (m *AssetModel) CountFirstRecorded(ctx context.Context, start, end time.Time) (int64, error) {
	window := bson.M{"$gte": start, "$lt": end}
	return m.coll.CountDocuments(ctx, bson.M{"$or": bson.A{
		bson.M{"first_seen_time": window},
		bson.M{"first_seen_time": nil, "create_time": window},
	}})
}

// PeriodRiskSummary counts and ranks the same stream of normalized records.
// A second query could observe changes absent from the counts.
func (m *VulModel) PeriodRiskSummary(ctx context.Context, start, end time.Time) (map[string]int64, []Vul, error) {
	cur, err := m.coll.Aggregate(ctx, []bson.M{
		{"$match": bson.M{"create_time": bson.M{"$gte": start, "$lt": end}}},
		{"$project": bson.M{"authority": 1, "vul_name": 1, "create_time": 1, "status": 1, "disposition": 1, "severity": NormalizedVulSeverityExpr()}},
		{"$facet": bson.M{
			"groups": []bson.M{{"$group": bson.M{"_id": "$severity", "count": bson.M{"$sum": 1}}}},
			"top": []bson.M{
				{"$match": bson.M{"severity": bson.M{"$in": bson.A{"critical", "high"}}}},
				{"$sort": bson.D{{Key: "severity", Value: 1}, {Key: "create_time", Value: -1}, {Key: "_id", Value: -1}}},
				{"$limit": 10},
			},
		}},
	})
	if err != nil {
		return nil, nil, err
	}
	defer cur.Close(ctx)
	var result struct {
		Groups []struct {
			ID    string `bson:"_id"`
			Count int64  `bson:"count"`
		} `bson:"groups"`
		Top []Vul `bson:"top"`
	}
	if !cur.Next(ctx) {
		if err := cur.Err(); err != nil {
			return nil, nil, err
		}
		return nil, nil, errors.New("missing period summary")
	}
	if err := cur.Decode(&result); err != nil {
		return nil, nil, err
	}
	if result.Groups == nil || result.Top == nil {
		return nil, nil, errors.New("incomplete period summary")
	}
	counts := make(map[string]int64)
	for _, row := range result.Groups {
		counts[NormalizeVulSeverity(row.ID)] += row.Count
	}
	return counts, result.Top, nil
}

// CertificateAlertStages selects the latest observation per endpoint. Callers
// with a restricted scope must prepend their authorization match before these
// stages, so a renewal in another task cannot suppress an alert.
func CertificateAlertStages(now time.Time) []bson.M {
	// An unexpired replacement must suppress the old certificate even when
	// the replacement falls outside the reminder window. Keep history intact.
	host := bson.M{"$trim": bson.M{"input": bson.M{"$ifNull": bson.A{"$host", ""}}}}
	legacy := bson.M{"$trim": bson.M{"input": bson.M{"$ifNull": bson.A{"$authority", ""}}}}
	port := bson.M{"$convert": bson.M{"input": "$port", "to": "int", "onNull": 0, "onError": 0}}
	endpoint := bson.M{"$cond": bson.A{
		bson.M{"$and": bson.A{bson.M{"$ne": bson.A{host, ""}}, bson.M{"$gt": bson.A{port, 0}}, bson.M{"$lte": bson.A{port, 65535}}}},
		bson.M{"$concat": bson.A{host, ":", bson.M{"$toString": port}}},
		legacy,
	}}
	// Historical IPv6 authorities can use brackets around the host.
	identity := bson.M{"$toLower": "$authority"}
	for _, bracket := range []string{"[", "]"} {
		identity = bson.M{"$replaceAll": bson.M{"input": identity, "find": bracket, "replacement": ""}}
	}
	return []bson.M{
		{"$match": bson.M{"update_time": bson.M{"$lte": now}}},
		{"$project": bson.M{"authority": endpoint, "not_after": 1, "update_time": 1}},
		{"$match": bson.M{"authority": bson.M{"$ne": ""}}},
		{"$sort": bson.D{{Key: "update_time", Value: -1}, {Key: "_id", Value: -1}}},
		{"$group": bson.M{"_id": identity, "latest": bson.M{"$first": "$$ROOT"}}},
		{"$replaceRoot": bson.M{"newRoot": "$latest"}},
		{"$match": bson.M{"not_after": bson.M{"$gt": time.Time{}, "$lte": now.AddDate(0, 0, 7)}}},
		{"$sort": bson.D{{Key: "not_after", Value: 1}, {Key: "_id", Value: 1}}},
	}
}

func (m *CertModel) ReportAlerts(ctx context.Context, now time.Time) ([]*Cert, error) {
	cur, err := m.coll.Aggregate(ctx, CertificateAlertStages(now), options.Aggregate().SetAllowDiskUse(true))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	var certs []*Cert
	if err := cur.All(ctx, &certs); err != nil {
		return nil, err
	}
	return certs, nil
}
