package mcpbridge

import (
	"context"
	"slices"
	"time"

	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type historyQuery struct {
	projectPage
	AssetID string `json:"assetId" jsonschema:"A record ID returned by list_inventory_records."`
}

type compareQuery struct {
	projectInput
	AssetID string `json:"assetId"`
	From    string `json:"fromVersion" jsonschema:"A version ID from list_asset_history."`
	To      string `json:"toVersion" jsonschema:"A different version of the same record."`
}

type historyRow struct {
	ID      primitive.ObjectID `bson:"_id"`
	At      time.Time          `bson:"create_time"`
	Changes int                `bson:"changes"`
}

type historyItem struct {
	ID      string `json:"versionId"`
	At      string `json:"createdAt,omitempty"`
	Changes int    `json:"changes"`
}

type versionDelta struct {
	From     string `json:"fromVersion"`
	To       string `json:"toVersion"`
	Labels   bool   `json:"labelsChanged"`
	Source   bool   `json:"sourceChanged"`
	Task     bool   `json:"assignmentChanged"`
	Category bool   `json:"categoryChanged"`
}

// The older collection also holds snapshots keyed by a shared authority.
// Never infer the historical owner from today's host or address.
func (v orgRead) historyFilter(ctx context.Context, assetID string) (bson.M, error) {
	_, err := fetchRecord[struct{}](ctx, v.db.Collection("asset"), v.owned(), bson.M{"_id": 1}, assetID)
	if err != nil {
		return nil, err
	}
	return bson.M{"org_id": v.org.Id.Hex(), "assetId": assetID,
		"$expr": bson.M{"$and": bson.A{scalar("org_id"), scalar("assetId")}}}, nil
}

func (v orgRead) history(ctx context.Context, q historyQuery) (results[historyItem], error) {
	filter, err := v.historyFilter(ctx, q.AssetID)
	if err != nil {
		return results[historyItem]{}, err
	}
	fields := bson.M{"create_time": 1, "changes": bson.M{"$size": arrayOrEmpty("changes")}}
	return readPage(ctx, v.db.Collection("asset_history"), filter, fields, q.paging, func(r historyRow) (historyItem, error) {
		id, err := objectKey(r.ID)
		return historyItem{ID: id, At: iso(r.At), Changes: r.Changes}, err
	})
}

func (v orgRead) compareVersions(ctx context.Context, q compareQuery) (versionDelta, error) {
	if q.From == q.To {
		return versionDelta{}, denied
	}
	filter, err := v.historyFilter(ctx, q.AssetID)
	if err != nil {
		return versionDelta{}, err
	}
	read := func(id string) (model.AssetHistory, error) {
		return fetchRecord[model.AssetHistory](ctx, v.db.Collection("asset_history"), filter, bson.M{
			"labels": 1, "category": 1, "source": 1, "business_task_id": 1, "taskId": 1,
		}, id)
	}
	a, err := read(q.From)
	if err != nil {
		return versionDelta{}, err
	}
	b, err := read(q.To)
	if err != nil {
		return versionDelta{}, err
	}
	assignment := func(row model.AssetHistory) string {
		if row.BusinessTaskID != nil {
			return *row.BusinessTaskID
		}
		return row.TaskId
	}
	slices.Sort(a.Labels)
	slices.Sort(b.Labels)
	return versionDelta{From: q.From, To: q.To, Labels: !slices.Equal(a.Labels, b.Labels),
		Category: a.Category != b.Category, Source: a.Source != b.Source, Task: assignment(a) != assignment(b)}, nil
}

type changeQuery struct {
	taskInput
	paging
	Change string `json:"change,omitempty" jsonschema:"Optional filter: added, updated or resolved."`
}

type changeItem struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Change string `json:"change"`
	At     string `json:"createdAt,omitempty"`
}

type changeResult struct {
	List     []changeItem `json:"list"`
	Total    int64        `json:"total"`
	Added    int64        `json:"added"`
	Updated  int64        `json:"updated"`
	Resolved int64        `json:"resolved"`
}

func (v taskRead) changeEvents(ctx context.Context, q changeQuery) (changeResult, error) {
	offset, size, err := q.bounds()
	if err != nil {
		return changeResult{}, err
	}
	filter := v.records("task_id")
	switch q.Change {
	case "added", "updated", "resolved":
		filter["change_type"] = q.Change
	case "":
	default:
		return changeResult{}, denied
	}
	data, err := one[struct {
		Rows   []model.ScanDiff
		Counts []changeResult
	}](ctx, v.db.Collection("scan_diff"), bson.A{
		bson.M{"$match": filter}, bson.M{"$sort": bson.M{"_id": -1}},
		bson.M{"$project": bson.M{"diff_type": 1, "change_type": 1, "create_time": 1}},
		bson.M{"$facet": bson.M{
			"rows": bson.A{bson.M{"$skip": offset}, bson.M{"$limit": size}},
			"counts": bson.A{bson.M{"$group": bson.M{
				"_id": nil, "total": bson.M{"$sum": 1}, "added": sumIf(equals("change_type", "added")),
				"updated": sumIf(equals("change_type", "updated")), "resolved": sumIf(equals("change_type", "resolved")),
			}}},
		}},
	})
	if err != nil {
		return changeResult{}, err
	}
	var out changeResult
	if len(data.Counts) != 0 {
		out = data.Counts[0]
	}
	out.List = make([]changeItem, 0, len(data.Rows))
	for _, row := range data.Rows {
		id, err := objectKey(row.Id)
		if err != nil {
			return changeResult{}, err
		}
		out.List = append(out.List, changeItem{ID: id, Kind: state(row.DiffType, "asset", "vul"),
			Change: state(row.ChangeType, "added", "updated", "resolved"), At: iso(row.CreateTime)})
	}
	return out, nil
}
