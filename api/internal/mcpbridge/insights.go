package mcpbridge

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"cscan/internal/model"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// No tool accepts a route, collection, projection, expression or sort key.
// The organization is explicit even for grants containing just one project.
type projectInput struct {
	ProjectID string `json:"projectId" jsonschema:"An authorized organization ID from list_projects."`
}

func (q projectInput) projectID() string { return q.ProjectID }

type taskInput struct {
	projectInput
	TaskID string `json:"taskId" jsonschema:"The exact task record ID from list_tasks. It must belong to projectId."`
}

func (q taskInput) taskID() string { return q.TaskID }

type paging struct {
	PageIndex int `json:"pageIndex,omitempty" jsonschema:"One-based page number. Default 1."`
	PageSize  int `json:"pageSize,omitempty" jsonschema:"Rows per page. Default 20 and maximum 100."`
}

func (q paging) bounds() (int, int, error) {
	p := page{Index: q.PageIndex, Size: q.PageSize}
	offset, err := p.bounds()
	if err != nil || p.Size > 100 {
		return 0, 0, denied
	}
	return offset, p.Size, nil
}

type results[T any] struct {
	List  []T   `json:"list"`
	Total int64 `json:"total"`
}

type orgRead struct {
	db  *mongo.Database
	org model.Organization
}

type taskRead struct {
	orgRead
	task model.MainTask
}

func registerOrg[I interface{ projectID() string }, O any](server *mcp.Server, s *service, name, description string, fn func(orgRead, context.Context, I) (O, error)) {
	register(server, name, description, func(ctx context.Context, in I) (O, []string, error) {
		var zero O
		org, ok := caller(ctx).org(in.projectID())
		if !ok || org.Id.IsZero() {
			return zero, nil, denied
		}
		ids := []string{org.Id.Hex()}
		reader := orgRead{db: s.db, org: org}
		out, err := fn(reader, ctx, in)
		if err != nil {
			return zero, ids, err
		}
		return out, ids, nil
	})
}

func registerTask[I interface {
	projectID() string
	taskID() string
}, O any](server *mcp.Server, s *service, name, description string, fn func(taskRead, context.Context, I) (O, error)) {
	registerOrg(server, s, name, description, func(view orgRead, ctx context.Context, in I) (O, error) {
		return withTask(ctx, view, in.taskID(), func(task taskRead) (O, error) {
			return fn(task, ctx, in)
		})
	})
}

func withTask[O any](ctx context.Context, view orgRead, id string, read func(taskRead) (O, error)) (O, error) {
	var zero O
	task, err := view.resolveTask(ctx, id)
	if err != nil {
		return zero, err
	}
	out, err := read(taskRead{orgRead: view, task: task})
	if err != nil {
		return zero, err
	}
	// A task can move while a multi-collection query is being read.
	after, err := view.resolveTask(ctx, id)
	if err != nil {
		return zero, err
	}
	if after.TaskId != task.TaskId {
		return zero, denied
	}
	return out, nil
}

// Mongo equality alone matches elements of arrays. Never accept an array as
// the owner or task key, including on count-only and paginated queries.
func scalar(key string) bson.M {
	return bson.M{"$eq": bson.A{bson.M{"$type": "$" + key}, "string"}}
}

func (v orgRead) owned() bson.M {
	return bson.M{"org_id": v.org.Id.Hex(), "$expr": scalar("org_id")}
}

// Main IDs are canonical UUIDs. A child ID stored as a main alias would
// otherwise let a second organization claim the first task's saved rows.
var mainUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (v orgRead) resolveTask(ctx context.Context, raw string) (model.MainTask, error) {
	var task model.MainTask
	id, ok := exactID(raw)
	if !ok {
		return task, denied
	}
	filter := v.owned()
	filter["_id"] = id
	err := v.db.Collection("maintask").FindOne(ctx, filter, options.FindOne().SetProjection(bson.M{
		"org_id": 1, "task_id": 1, "status": 1, "progress": 1,
		"sub_task_count": 1, "sub_task_done": 1, "batch_count": 1, "archived": 1,
	})).Decode(&task)
	if err != nil {
		return task, readFailure(err)
	}
	if task.Id != id || task.OrgId != v.org.Id.Hex() ||
		(task.TaskId != "" && task.TaskId != id.Hex() && !mainUUID.MatchString(task.TaskId)) {
		return task, denied
	}
	// Older report and event writers used a business UUID or a child ID
	// alongside the Mongo primary key. Ambiguous aliases cannot prove scope.
	aliases := model.ReportTaskFilter("task_id", &task)
	aliases["_id"] = bson.M{"$ne": id}
	n, err := v.db.Collection("maintask").CountDocuments(ctx, aliases, options.Count().SetLimit(1))
	if err != nil {
		return task, unavailable
	}
	if n != 0 {
		return task, denied
	}
	return task, nil
}

func (v taskRead) records(field string) bson.M {
	filter := model.ReportTaskFilter(field, &v.task)
	filter["$expr"] = bson.M{"$and": bson.A{
		scalar(field),
		bson.M{"$or": bson.A{
			bson.M{"$eq": bson.A{bson.M{"$type": "$org_id"}, "missing"}},
			bson.M{"$eq": bson.A{"$org_id", v.org.Id.Hex()}},
		}},
	}}
	return filter
}

type savedRecordInput struct {
	taskInput
	AssetID optionalID `json:"assetId,omitempty" jsonschema:"Optional inventory row ID from this organization and task. Omit for task totals."`
}

func (v taskRead) linkedAssets() bson.M {
	legacy := model.ReportTaskFilter("taskId", &v.task)
	legacy["business_task_id"] = bson.M{"$exists": false}
	legacy["$expr"] = scalar("taskId")
	owner := v.owned()
	owner["$or"] = bson.A{
		bson.M{"business_task_id": v.task.Id.Hex(), "$expr": scalar("business_task_id")}, legacy,
	}
	return owner
}

// A caller can narrow a task to a known inventory row, never supply an
// address. Check both sides of the join. A shared endpoint alone proves
// neither organization ownership nor task membership.
func (v taskRead) savedRecordFilter(ctx context.Context, id optionalID) (bson.M, error) {
	if id == "" {
		return bson.M{}, nil
	}
	row, err := fetchRecord[inventoryRow](ctx, v.db.Collection("asset"), v.linkedAssets(),
		bson.M{"host": 1, "port": 1}, string(id))
	if err != nil {
		return nil, err
	}
	if row.Host == "" || row.Port < 1 || row.Port > 65535 {
		return nil, denied
	}
	// Use the same normalized host as renewal grouping. A renewal with a
	// different case must still suppress an older certificate.
	host := bson.M{"$cond": bson.A{scalar("host"), "$host", ""}}
	return bson.M{"port": row.Port, "$expr": bson.M{"$and": bson.A{
		bson.M{"$eq": bson.A{bson.M{"$toLower": host}, bson.M{"$literal": strings.ToLower(row.Host)}}},
		bson.M{"$isNumber": "$port"},
	}}}, nil
}

func (v taskRead) savedRecords(field string, record bson.M) bson.M {
	if len(record) == 0 {
		return v.records(field)
	}
	return bson.M{"$and": bson.A{v.records(field), record}}
}

func readFailure(err error) error {
	if errors.Is(err, mongo.ErrNoDocuments) || errors.Is(err, model.ErrReportOwnerMismatch) ||
		errors.Is(err, model.ErrReportVersionMismatch) {
		return denied
	}
	return unavailable
}

func iso(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func one[T any](ctx context.Context, c *mongo.Collection, pipeline bson.A) (T, error) {
	var out T
	cur, err := c.Aggregate(ctx, pipeline)
	if err != nil {
		return out, unavailable
	}
	defer cur.Close(ctx)
	if !cur.Next(ctx) || cur.Decode(&out) != nil || cur.Err() != nil {
		return out, unavailable
	}
	return out, nil
}

// Empty scopes have a real zero total. Errors must never appear as zeroes.
func summarize[T any](ctx context.Context, c *mongo.Collection, filter, group bson.M) (T, error) {
	var out T
	cur, err := c.Aggregate(ctx, bson.A{bson.M{"$match": filter}, bson.M{"$group": group}})
	if err != nil {
		return out, unavailable
	}
	defer cur.Close(ctx)
	if (cur.Next(ctx) && cur.Decode(&out) != nil) || cur.Err() != nil {
		return out, unavailable
	}
	return out, nil
}

// Count and page the identical set of authorized, projected records. Results
// are built from explicit public fields, never by serializing a stored model.
func readPage[D, R any](ctx context.Context, c *mongo.Collection, filter, fields bson.M, q paging, row func(D) (R, error)) (results[R], error) {
	var empty results[R]
	offset, size, err := q.bounds()
	if err != nil {
		return empty, err
	}
	data, err := one[struct {
		Rows  []D
		Total []struct{ N int64 }
	}](ctx, c, bson.A{
		bson.M{"$match": filter}, bson.M{"$sort": bson.M{"_id": -1}},
		bson.M{"$project": fields},
		bson.M{"$facet": bson.M{
			"rows":  bson.A{bson.M{"$skip": offset}, bson.M{"$limit": size}},
			"total": bson.A{bson.M{"$count": "n"}},
		}},
	})
	if err != nil {
		return empty, err
	}
	out := results[R]{List: make([]R, 0, len(data.Rows))}
	if len(data.Total) == 1 {
		out.Total = data.Total[0].N
	}
	for _, d := range data.Rows {
		item, err := row(d)
		if err != nil {
			return empty, err
		}
		out.List = append(out.List, item)
	}
	return out, nil
}

func fetchRecord[D any](ctx context.Context, c *mongo.Collection, filter, fields bson.M, raw string) (D, error) {
	var out D
	id, ok := exactID(raw)
	if !ok {
		return out, denied
	}
	filter["_id"] = id
	err := c.FindOne(ctx, filter, options.FindOne().SetProjection(fields)).Decode(&out)
	if err != nil {
		return out, readFailure(err)
	}
	return out, nil
}

func state(value string, known ...string) string {
	if slices.Contains(known, value) {
		return value
	}
	return "unknown"
}

func objectKey(id primitive.ObjectID) (string, error) {
	if id.IsZero() {
		return "", denied
	}
	return id.Hex(), nil
}
