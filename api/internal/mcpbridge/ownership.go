package mcpbridge

import (
	"context"
	"errors"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type assetQuery struct {
	Kind   string              `json:"asset_type" jsonschema:"asset, app or subdomain"`
	Filter map[string][]string `json:"filter" jsonschema:"One project ID in project or one exact task label in task"`
	Index  int                 `json:"pageIndex,omitempty" jsonschema:"Page number from 1 to 10000. Default 1."`
	Size   int                 `json:"pageSize,omitempty" jsonschema:"Rows per page from 1 to 500. Default 20."`
}

type assetPage struct {
	List  []map[string]any `json:"list"`
	Total int              `json:"total"`
}

var appName = regexp.MustCompile("^[\\p{L}\\p{M}\\p{Nd} _()+&-]{1,64}$")

// The projection contains just the fields used by manual inventory reconciliation.
type inventoryRow struct {
	ID           primitive.ObjectID `bson:"_id"`
	Host         string             `bson:"host"`
	Domain       string             `bson:"domain"`
	Scheme       string             `bson:"service"`
	Port         int                `bson:"port"`
	App          string             `bson:"business_app"`
	Task         string             `bson:"taskId"`
	BusinessTask *string            `bson:"business_task_id"`
	IP           model.IP           `bson:"ip"`
}

// New manual records always have a business link field, even if the operator
// left the selection blank. Only older records use taskId for that selection.
func inventoryTaskMatch(id string) bson.A {
	return bson.A{
		bson.M{"business_task_id": id},
		bson.M{"business_task_id": bson.M{"$exists": false}, "taskId": id},
	}
}

func (row inventoryRow) linkedTask() string {
	if row.BusinessTask != nil {
		return *row.BusinessTask
	}
	return row.Task
}

type disclosure struct {
	orgID     string
	services  []map[string]any
	bindings  map[string][]string
	apps      []string
	addresses []string
	roots     []string
}

// The receiving application matches this namespace through its ICP field.
// This is an internal organization identifier, never a registration claim.
func (d disclosure) marker() string { return "CSCAN-ICP-" + d.orgID }

func (d *disclosure) deduplicate() {
	slices.Sort(d.apps)
	d.apps = slices.Compact(d.apps)
	slices.Sort(d.addresses)
	d.addresses = slices.Compact(d.addresses)
	slices.Sort(d.roots)
	d.roots = slices.Compact(d.roots)
}

func (d disclosure) scope() string {
	keys := slices.Concat(d.addresses, d.roots)
	if len(d.apps) > 0 {
		keys = append(keys, d.marker())
	}
	slices.Sort(keys)
	return strings.Join(slices.Compact(keys), "\n")
}

// Keep the submitted host and explicit bindings unchanged. The top-level
// grouping used by cscan's asset list belongs only to company metadata.
func (d *disclosure) add(row inventoryRow) ([]string, error) {
	if row.ID.IsZero() || row.Port < 1 || row.Port > 65535 || (row.Scheme != "http" && row.Scheme != "https") ||
		!model.ValidAssetHost(row.Host) {
		return nil, denied
	}
	item := map[string]any{"sourceId": row.ID.Hex()}
	var ips []string
	kind, group := model.ResolveAssetTarget(row.Host, "")
	switch kind {
	case model.AssetTargetTypeIP:
		item["ip"], item["port"], item["service"] = row.Host, strconv.Itoa(row.Port), strings.ToUpper(row.Scheme)
		ips = append(ips, row.Host)
	case model.AssetTargetTypeDomain:
		if strings.Trim(row.Host, ".0123456789") == "" {
			return nil, denied
		}
		host := row.Host
		if !(row.Scheme == "https" && row.Port == 443 || row.Scheme == "http" && row.Port == 80) {
			host += ":" + strconv.Itoa(row.Port)
		}
		item["url"], item["service"] = row.Scheme+"://"+host+"/", "http"
		for _, v := range row.IP.IpV4 {
			if addr, err := netip.ParseAddr(v.IPName); err != nil || !addr.Is4() {
				return nil, denied
			}
			ips = append(ips, v.IPName)
		}
		d.bindings[row.Host] = append(d.bindings[row.Host], ips...)
		d.roots = append(d.roots, group)
	default:
		return nil, denied
	}
	d.addresses = append(d.addresses, ips...)
	d.services = append(d.services, item)
	return ips, nil
}

func (d disclosure) domains() []map[string]any {
	rows := make([]map[string]any, 0, len(d.bindings))
	for _, host := range slices.Sorted(maps.Keys(d.bindings)) {
		item := map[string]any{"host": host}
		if bound := d.bindings[host]; len(bound) > 0 {
			slices.Sort(bound)
			item["ip"] = slices.Compact(bound)
		}
		rows = append(rows, item)
	}
	return rows
}

func exactID(raw string) (primitive.ObjectID, bool) {
	id, err := primitive.ObjectIDFromHex(raw)
	return id, err == nil && !id.IsZero() && id.Hex() == raw
}

func (s *service) selection(ctx context.Context, filter map[string][]string) (model.Organization, string, error) {
	var empty model.Organization
	if len(filter) != 1 {
		return empty, "", denied
	}
	if ids := filter["project"]; len(ids) == 1 {
		if org, ok := caller(ctx).org(ids[0]); ok {
			return org, "", nil
		}
	}
	names := filter["task"]
	if len(names) != 1 {
		return empty, "", denied
	}
	const sep = " [cscan:"
	pos := strings.LastIndex(names[0], sep)
	if pos < 0 || !strings.HasSuffix(names[0], "]") {
		return empty, "", denied
	}
	taskID, ok := exactID(names[0][pos+len(sep) : len(names[0])-1])
	if !ok {
		return empty, "", denied
	}
	var task model.MainTask
	owner := ownedByAny(caller(ctx).ids())
	owner["_id"] = taskID
	err := s.db.Collection("maintask").FindOne(ctx, owner,
		options.FindOne().SetProjection(bson.M{"name": 1, "org_id": 1})).Decode(&task)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return empty, "", denied
	}
	if err != nil {
		return empty, "", unavailable
	}
	org, ok := caller(ctx).org(task.OrgId)
	if !ok || names[0] != label(task.Name, taskID.Hex()) {
		return empty, "", denied
	}
	return org, taskID.Hex(), nil
}

// Reconcile administrator-registered inventory. A project may include assets
// without a task. A task selection must match the exact primary key and owner.
func (s *service) disclosure(ctx context.Context, filter map[string][]string) (disclosure, error) {
	if !localInventoryTransport() {
		return disclosure{}, denied
	}
	org, taskID, err := s.selection(ctx, filter)
	if err != nil {
		return disclosure{}, err
	}
	d, err := s.reconcile(ctx, org, taskID)
	if err == nil && len(d.services) == 0 {
		return disclosure{}, denied
	}
	return d, err
}

// Use the same inventory and ownership checks for paged reads and totals.
// Empty inventory is countable, but cannot establish an export scope.
func (s *service) reconcile(ctx context.Context, org model.Organization, taskID string) (disclosure, error) {
	d := disclosure{orgID: org.Id.Hex(), bindings: make(map[string][]string)}
	match := bson.M{"org_id": d.orgID, "$expr": scalar("org_id"), "source": "import"}
	if taskID != "" {
		match["$or"] = inventoryTaskMatch(taskID)
	}
	const limit = 5000
	assets := s.db.Collection("asset")
	cursor, err := assets.Find(ctx, match, options.Find().SetProjection(bson.M{
		"host": 1, "domain": 1, "service": 1, "port": 1, "business_app": 1, "taskId": 1, "business_task_id": 1, "ip.ipv4.ip": 1,
	}).SetSort(bson.D{{Key: "_id", Value: 1}}).SetLimit(limit+1))
	if err != nil {
		return d, unavailable
	}
	defer cursor.Close(ctx)
	var rows []inventoryRow
	if cursor.All(ctx, &rows) != nil || len(rows) > limit {
		return d, unavailable
	}
	archived, err := s.archivedTargets(ctx, rows)
	if err != nil {
		return d, err
	}
	tasks := make(map[primitive.ObjectID]struct{})
	for _, row := range rows {
		if archived[row.targetID()] {
			continue
		}
		// Exclude the entire stale registration before collecting any of
		// its ownership evidence. Other ownership conflicts still fail closed.
		if model.InvalidInventoryAddress(row.Host) || (row.App != "" && !slices.Contains(org.BusinessApps, row.App)) {
			continue
		}
		if task := row.linkedTask(); task != "" {
			id, ok := exactID(task)
			if !ok {
				return d, denied
			}
			tasks[id] = struct{}{}
		}
		if row.App != "" {
			if !appName.MatchString(row.App) {
				return d, denied
			}
			d.apps = append(d.apps, row.App)
		}
		if _, err := d.add(row); err != nil {
			return d, err
		}
	}
	if len(tasks) > 0 {
		n, err := s.db.Collection("maintask").CountDocuments(ctx, bson.M{
			"_id": bson.M{"$in": slices.Collect(maps.Keys(tasks))}, "org_id": d.orgID, "$expr": scalar("org_id"),
		})
		if err != nil {
			return d, unavailable
		}
		if n != int64(len(tasks)) {
			return d, denied
		}
	}
	d.deduplicate()
	one := options.Count().SetLimit(1)
	if len(d.apps) > 0 {
		// A name-only app is globally unique in the receiving store.
		n, err := s.organizationCollection().CountDocuments(ctx, bson.M{
			"_id": bson.M{"$ne": org.Id}, "business_apps": bson.M{"$in": d.apps},
		}, one)
		if err != nil {
			return d, unavailable
		}
		if n != 0 {
			return d, denied
		}
	}
	if len(d.addresses) > 0 {
		in := bson.M{"$in": d.addresses}
		n, err := assets.CountDocuments(ctx, bson.M{
			"$expr": bson.M{"$ne": bson.A{"$org_id", d.orgID}}, "$or": bson.A{bson.M{"host": in}, bson.M{"ip.ipv4.ip": in}},
		}, one)
		if err != nil {
			return d, unavailable
		}
		if n != 0 {
			return d, denied
		}
	}
	return d, nil
}

func (s *service) listAssets(ctx context.Context, in assetQuery) (assetPage, []string, error) {
	out := assetPage{List: []map[string]any{}}
	p := page{Index: in.Index, Size: in.Size}
	offset, err := p.bounds()
	if err != nil {
		return out, nil, err
	}
	kind := normalizeKind(in.Kind)
	if kind != "asset" && kind != "subdomain" && kind != "app" {
		return out, nil, denied
	}
	d, err := s.disclosure(ctx, in.Filter)
	if err != nil {
		return out, nil, err
	}
	ids := []string{d.orgID}
	switch kind {
	case "app":
		for _, name := range d.apps {
			out.List = append(out.List, map[string]any{"name": name, "icp": d.marker()})
		}
	case "subdomain":
		out.List = d.domains()
	case "asset":
		out.List = d.services
	}
	n := len(out.List)
	out.Total = n
	out.List = out.List[min(n, offset):min(n, offset+p.Size)]
	return out, ids, nil
}
