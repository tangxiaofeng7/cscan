package mcpbridge

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type page struct {
	Index  int    `json:"pageIndex,omitempty" jsonschema:"Page number from 1 to 10000. Default 1."`
	Size   int    `json:"pageSize,omitempty" jsonschema:"Rows per page from 1 to 500. Default 20."`
	Search string `json:"search,omitempty" jsonschema:"Case-insensitive literal name search."`
}

func (p *page) bounds() (int, error) {
	if p.Index == 0 {
		p.Index = 1
	}
	if p.Size == 0 {
		p.Size = 20
	}
	if p.Index < 1 || p.Index > 10000 || p.Size < 1 || p.Size > 500 || len(p.Search) > 256 {
		return 0, errors.New("invalid pagination or search")
	}
	p.Search = strings.TrimSpace(p.Search)
	return (p.Index - 1) * p.Size, nil
}

type byID struct {
	ID string `json:"id"`
}

type inventoryQuery struct {
	ID     string     `json:"id"`
	TaskID optionalID `json:"taskId,omitempty"`
}

// Only an omitted ID may leave a query unfiltered. A pointer would also
// allow explicit null in the generated MCP schema and decode it as absent.
type optionalID string

func (id *optionalID) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil || value == "" {
		return denied
	}
	*id = optionalID(value)
	return nil
}

type projectRow struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Tag   string `json:"tag"`
	Count int64  `json:"AssetCount"`
}

type projectsResult struct {
	Result map[string][]projectRow `json:"result"`
	Tag    map[string]int          `json:"tag"`
}

type inventory struct {
	ID           string `json:"id"`
	TaskID       string `json:"taskId,omitempty"`
	Assets       int64  `json:"assets"`
	Tasks        int64  `json:"tasks"`
	Addresses    int64  `json:"addresses"`
	BusinessApps int64  `json:"businessApps"`
}

// ARTEX creates companies from a top-level name before fetching any assets.
// Keep metadata nested to avoid leaving an empty company on a rejected import.
type metadataResult struct {
	Project     projectRow `json:"project"`
	AssetExport bool       `json:"assetExport"`
	Name        string     `json:"name,omitempty"`
	Target      string     `json:"target,omitempty"`
}

func (s *service) metadata(ctx context.Context, in byID) (metadataResult, []string, error) {
	row, ids, err := s.project(ctx, in)
	result := metadataResult{Project: row}
	if err != nil {
		return result, ids, err
	}
	// The export scope contains literal addresses. A metadata-only service
	// must not disclose them through get_project when list_assets is closed.
	if !slices.Contains(caller(ctx).config.AllowedTools, "list_assets") {
		return result, ids, nil
	}
	view, err := s.disclosure(ctx, map[string][]string{"project": {in.ID}})
	if errors.Is(err, denied) {
		return result, ids, nil
	}
	if err != nil {
		return result, ids, err
	}
	result.Name, result.Target, result.AssetExport = row.Name, view.scope(), true
	return result, ids, nil
}

func label(name, id string) string {
	return strings.Join(strings.Fields(name), " ") + " [cscan:" + id + "]"
}

func (p identity) org(id string) (model.Organization, bool) {
	for _, org := range p.organizations {
		if org.Id.Hex() == id {
			return org, true
		}
	}
	return model.Organization{}, false
}

func (p identity) ids() []string {
	out := make([]string, 0, len(p.organizations))
	for _, org := range p.organizations {
		out = append(out, org.Id.Hex())
	}
	return out
}

func ownedByAny(ids []string) bson.M {
	return bson.M{"org_id": bson.M{"$in": ids}, "$expr": scalar("org_id")}
}

// Return counts only. No raw asset document is ever loaded by this endpoint.
func (s *service) counts(ctx context.Context, ids []string) (map[string]int64, error) {
	out := map[string]int64{}
	if len(ids) == 0 {
		return out, nil
	}
	c, err := s.db.Collection("asset").Aggregate(ctx, bson.A{
		bson.M{"$match": ownedByAny(ids)},
		bson.M{"$group": bson.M{"_id": "$org_id", "n": bson.M{"$sum": 1}}},
	})
	if err != nil {
		return nil, unavailable
	}
	defer c.Close(ctx)
	var rows []struct {
		ID string `bson:"_id"`
		N  int64  `bson:"n"`
	}
	if c.All(ctx, &rows) != nil {
		return nil, unavailable
	}
	for _, row := range rows {
		out[row.ID] = row.N
	}
	return out, nil
}

func (s *service) projects(ctx context.Context, in page) (projectsResult, []string, error) {
	var result projectsResult
	offset, err := in.bounds()
	if err != nil {
		return result, nil, err
	}
	rows := []projectRow{}
	for _, o := range caller(ctx).organizations {
		id := o.Id.Hex()
		name := label(o.Name, id)
		if strings.Contains(strings.ToLower(name), strings.ToLower(in.Search)) {
			rows = append(rows, projectRow{ID: id, Name: name, Tag: "cscan"})
		}
	}
	total := len(rows)
	rows = rows[min(offset, total):min(offset+in.Size, total)]
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	counts, err := s.counts(ctx, ids)
	if err != nil {
		return result, ids, err
	}
	for i := range rows {
		rows[i].Count = counts[rows[i].ID]
	}
	// cscan has a single project tag. Return its page alongside the All
	// view so every tag reported in Tag is addressable by name.
	result.Result = map[string][]projectRow{"All": rows, "cscan": rows}
	result.Tag = map[string]int{"All": total, "cscan": total}
	return result, ids, nil
}

func (s *service) project(ctx context.Context, in byID) (projectRow, []string, error) {
	o, ok := caller(ctx).org(in.ID)
	if !ok {
		return projectRow{}, nil, denied
	}
	ids := []string{in.ID}
	counts, err := s.counts(ctx, ids)
	if err != nil {
		return projectRow{}, ids, err
	}
	return projectRow{ID: in.ID, Name: label(o.Name, in.ID), Tag: "cscan", Count: counts[in.ID]}, ids, nil
}

// Summary scope is always the authorized organization, optionally narrowed
// to a single main task. An invalid task must never widen the query.
func (s *service) summary(ctx context.Context, in inventoryQuery) (inventory, []string, error) {
	org, ok := caller(ctx).org(in.ID)
	if !ok {
		return inventory{}, nil, denied
	}
	ids := []string{in.ID}
	view := orgRead{db: s.db, org: org}
	if in.TaskID != "" {
		result, err := withTask(ctx, view, string(in.TaskID), func(task taskRead) (inventory, error) {
			return view.inventoryTotals(ctx, task.linkedAssets(), inventory{ID: in.ID, TaskID: task.task.Id.Hex(), Tasks: 1})
		})
		return result, ids, err
	}
	n, err := s.db.Collection("maintask").CountDocuments(ctx, view.owned())
	if err != nil {
		return inventory{}, ids, unavailable
	}
	result, err := view.inventoryTotals(ctx, view.owned(), inventory{ID: in.ID, Tasks: n, BusinessApps: int64(len(org.BusinessApps))})
	return result, ids, err
}

func (v orgRead) inventoryTotals(ctx context.Context, assetFilter bson.M, result inventory) (inventory, error) {
	// The database computes totals from the same records. Only counts leave
	// the aggregation, even when the caller cannot access inventory details.
	facets := bson.M{
		"assets": bson.A{bson.M{"$count": "n"}},
		"addresses": bson.A{
			bson.M{"$project": bson.M{"addresses": model.AssetAddressSet()}},
			bson.M{"$unwind": "$addresses"},
			bson.M{"$group": bson.M{"_id": "$addresses"}},
			bson.M{"$count": "n"},
		},
	}
	if result.TaskID != "" && len(v.org.BusinessApps) != 0 {
		facets["apps"] = bson.A{
			bson.M{"$match": bson.M{"$expr": v.registeredApp()}},
			bson.M{"$group": bson.M{"_id": "$business_app"}},
			bson.M{"$count": "n"},
		}
	}
	count := func(field string) bson.M {
		return bson.M{"$ifNull": bson.A{bson.M{"$arrayElemAt": bson.A{"$" + field + ".n", 0}}, 0}}
	}
	counts, err := one[struct{ Assets, Addresses, Apps int64 }](ctx, v.db.Collection("asset"), bson.A{
		bson.M{"$match": assetFilter},
		bson.M{"$facet": facets},
		bson.M{"$project": bson.M{"assets": count("assets"), "addresses": count("addresses"), "apps": count("apps")}},
	})
	if err != nil {
		return inventory{}, err
	}
	result.Assets, result.Addresses = counts.Assets, counts.Addresses
	if result.TaskID != "" {
		result.BusinessApps = counts.Apps
	}
	return result, nil
}

type taskRow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Project  string `json:"project"`
	Status   string `json:"status"`
	Progress int    `json:"progress"`
	Created  string `json:"creatTime,omitempty"` // ARTEX uses this spelling.
	Started  string `json:"startTime,omitempty"`
	Ended    string `json:"endTime,omitempty"`
}

type taskResult struct {
	List  []taskRow `json:"list"`
	Total int64     `json:"total"`
}

// Keep targets, task configuration and execution results out of both queries.
func taskProjection() bson.M {
	return bson.M{
		"_id": 1, "name": 1, "org_id": 1, "status": 1, "progress": 1,
		"create_time": 1, "start_time": 1, "end_time": 1,
	}
}

func asTaskRow(task model.MainTask) taskRow {
	id := task.Id.Hex()
	row := taskRow{
		ID: id, Project: task.OrgId, Name: label(task.Name, id),
		Status: task.Status, Progress: task.Progress,
	}
	if !task.CreateTime.IsZero() {
		row.Created = task.CreateTime.UTC().Format(time.RFC3339)
	}
	if task.StartTime != nil {
		row.Started = task.StartTime.UTC().Format(time.RFC3339)
	}
	if task.EndTime != nil {
		row.Ended = task.EndTime.UTC().Format(time.RFC3339)
	}
	return row
}

func (s *service) getTask(ctx context.Context, in byID) (taskRow, []string, error) {
	id, ok := exactID(in.ID)
	if !ok {
		return taskRow{}, nil, denied
	}
	orgs := caller(ctx).ids()
	if len(orgs) == 0 {
		return taskRow{}, nil, denied
	}
	filter := ownedByAny(orgs)
	filter["_id"] = id
	var task model.MainTask
	err := s.db.Collection("maintask").FindOne(ctx, filter, options.FindOne().SetProjection(taskProjection())).Decode(&task)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return taskRow{}, nil, denied
	}
	if err != nil {
		return taskRow{}, nil, unavailable
	}
	if task.Id != id || !slices.Contains(orgs, task.OrgId) {
		return taskRow{}, nil, denied
	}
	return asTaskRow(task), []string{task.OrgId}, nil
}

func (s *service) tasks(ctx context.Context, in page) (taskResult, []string, error) {
	out := taskResult{List: []taskRow{}}
	offset, err := in.bounds()
	if err != nil {
		return out, nil, err
	}
	orgs := caller(ctx).ids()
	if len(orgs) == 0 {
		return out, nil, nil
	}
	filter := ownedByAny(orgs)
	if in.Search != "" {
		filter["name"] = bson.M{"$regex": regexp.QuoteMeta(in.Search), "$options": "i"}
	}
	// Count and page the same authorized matches, including past the last page.
	c, err := s.db.Collection("maintask").Aggregate(ctx, bson.A{
		bson.M{"$match": filter},
		bson.M{"$sort": bson.M{"_id": -1}},
		bson.M{"$project": taskProjection()},
		bson.M{"$facet": bson.M{
			"total": bson.A{bson.M{"$count": "n"}},
			"list":  bson.A{bson.M{"$skip": offset}, bson.M{"$limit": in.Size}},
		}},
	})
	if err != nil {
		return out, nil, unavailable
	}
	defer c.Close(ctx)
	var result struct {
		Total []struct{ N int64 }
		List  []model.MainTask
	}
	if !c.Next(ctx) || c.Decode(&result) != nil {
		return out, nil, unavailable
	}
	if len(result.Total) > 0 {
		out.Total = result.Total[0].N
	}
	ids := []string{}
	for _, task := range result.List {
		if !slices.Contains(orgs, task.OrgId) {
			return taskResult{}, nil, denied
		}
		if !slices.Contains(ids, task.OrgId) {
			ids = append(ids, task.OrgId)
		}
		out.List = append(out.List, asTaskRow(task))
	}
	return out, ids, nil
}
