package mcpbridge

import (
	"context"
	"slices"
	"time"

	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type projectPage struct {
	projectInput
	paging
}

type inventoryQuality struct {
	Total         int64 `json:"total"`
	Registered    int64 `json:"registered"`
	Unregistered  int64 `json:"unregistered"`
	Manual        int64 `json:"manual"`
	WithAddresses int64 `json:"withAddresses"`
	WithLabels    int64 `json:"withLabels"`
	Web           int64 `json:"web"`
	New           int64 `json:"new"`
	Updated       int64 `json:"updated"`
}

func equals(field string, value any) bson.M {
	return bson.M{"$eq": bson.A{"$" + field, value}}
}

func nonempty(field string) bson.M {
	return bson.M{"$and": bson.A{scalar(field), bson.M{"$ne": bson.A{"$" + field, ""}}}}
}

func arrayOrEmpty(field string) bson.M {
	return bson.M{"$cond": bson.A{bson.M{"$isArray": "$" + field}, "$" + field, bson.A{}}}
}

func hasItems(list any) bson.M {
	return bson.M{"$gt": bson.A{bson.M{"$size": list}, 0}}
}

func sumIf(condition any) bson.M {
	return bson.M{"$sum": bson.M{"$cond": bson.A{condition, 1, 0}}}
}

// Match the inventory's siteRecordFilter, including legacy web records
// without an is_http flag and excluding placeholders without a service port.
func siteRecordExpr() bson.M {
	return bson.M{"$and": bson.A{
		bson.M{"$isNumber": "$port"}, bson.M{"$gt": bson.A{"$port", 0}},
		bson.M{"$or": bson.A{equals("is_http", true),
			bson.M{"$in": bson.A{"$service", bson.A{"http", "https"}}},
			nonempty("title"), nonempty("screenshot")}},
	}}
}

func (v orgRead) registeredApp() bson.M {
	// Treat arbitrary organization labels as data, never as field expressions.
	apps := append([]string{}, v.org.BusinessApps...)
	return bson.M{"$and": bson.A{nonempty("business_app"),
		bson.M{"$in": bson.A{"$business_app", bson.M{"$literal": apps}}}}}
}

func (v orgRead) inventoryQuality(ctx context.Context, _ projectInput) (inventoryQuality, error) {
	group := bson.M{
		"_id": nil, "total": bson.M{"$sum": 1}, "registered": sumIf(v.registeredApp()),
		"manual": sumIf(equals("source", "import")), "web": sumIf(siteRecordExpr()),
		"withaddresses": sumIf(hasItems(model.AssetAddressSet())), "withlabels": sumIf(hasItems(arrayOrEmpty("labels"))),
		"new": sumIf(equals("new", true)), "updated": sumIf(equals("update", true)),
	}
	out, err := summarize[inventoryQuality](ctx, v.db.Collection("asset"), v.owned(), group)
	out.Unregistered = out.Total - out.Registered
	return out, err
}

type mediaSummary struct {
	Total       int64 `json:"total"`
	Screenshots int64 `json:"screenshots"`
	Icons       int64 `json:"icons"`
	UniqueIcons int64 `json:"uniqueIcons"`
	Classified  int64 `json:"classified"`
	WithBoth    int64 `json:"withBoth"`
}

func (v orgRead) media(ctx context.Context, _ projectInput) (mediaSummary, error) {
	icon, image := nonempty("icon_hash"), nonempty("screenshot")
	data, err := one[struct {
		Summary []mediaSummary
		Icons   []struct{ N int64 }
	}](ctx, v.db.Collection("asset"), bson.A{
		bson.M{"$match": v.owned()},
		bson.M{"$facet": bson.M{
			"summary": bson.A{bson.M{"$group": bson.M{
				"_id": nil, "total": bson.M{"$sum": 1}, "icons": sumIf(icon), "screenshots": sumIf(image),
				"withboth":   sumIf(bson.M{"$and": bson.A{icon, image}}),
				"classified": sumIf(bson.M{"$or": bson.A{hasItems(arrayOrEmpty("app")), hasItems(arrayOrEmpty("fingerprints"))}}),
			}}},
			"icons": bson.A{bson.M{"$match": bson.M{"$expr": icon}}, bson.M{"$group": bson.M{"_id": "$icon_hash"}}, bson.M{"$count": "n"}},
		}},
	})
	if err != nil || len(data.Summary) == 0 {
		return mediaSummary{}, err
	}
	out := data.Summary[0]
	if len(data.Icons) == 1 {
		out.UniqueIcons = data.Icons[0].N
	}
	return out, nil
}

type distributionQuery struct {
	projectInput
	paging
	GroupBy string `json:"groupBy" jsonschema:"One of application, businessApp, domain, ip, port, site, icon, label or status."`
}

type groupSize struct {
	Records int64 `bson:"records" json:"records"`
	Groups  int64 `bson:"groups" json:"groups"`
}

type distribution struct {
	GroupBy string      `json:"groupBy"`
	Total   int64       `json:"total"`
	Buckets int64       `json:"buckets"`
	List    []groupSize `json:"list"`
}

// The distribution is a histogram, not a list of values. A bucket of
// {records: 3, groups: 2} means two distinct groups each have three rows.
func (v orgRead) distribution(ctx context.Context, q distributionQuery) (distribution, error) {
	offset, size, err := q.bounds()
	if err != nil {
		return distribution{}, err
	}
	var values any
	filter := v.owned()
	single := func(field string, ok any) bson.M {
		return bson.M{"$cond": bson.A{ok, bson.A{"$" + field}, bson.A{}}}
	}
	switch q.GroupBy {
	case "application":
		values = bson.M{"$setUnion": bson.A{arrayOrEmpty("app"), bson.A{}}}
	case "label":
		values = bson.M{"$setUnion": bson.A{arrayOrEmpty("labels"), bson.A{}}}
	case "status":
		values = single("status", nonempty("status"))
	case "businessApp":
		values = single("business_app", v.registeredApp())
	case "domain":
		filter = bson.M{"$and": bson.A{filter, model.DomainViewFilter(nil)}}
		values = bson.A{model.AssetDomainKey()}
	case "ip":
		values = model.AssetAddressSet()
	case "port":
		values = single("port", bson.M{"$and": bson.A{bson.M{"$isNumber": "$port"},
			bson.M{"$gte": bson.A{"$port", 1}}, bson.M{"$lte": bson.A{"$port", 65535}}}})
	case "site":
		values = single("host", bson.M{"$and": bson.A{siteRecordExpr(), nonempty("host")}})
	case "icon":
		values = single("icon_hash", nonempty("icon_hash"))
	default:
		return distribution{}, denied
	}
	data, err := one[struct {
		List   []groupSize
		Totals []struct{ N, Groups int64 }
	}](ctx, v.db.Collection("asset"), bson.A{
		bson.M{"$match": filter}, bson.M{"$project": bson.M{"value": values}},
		bson.M{"$unwind": "$value"}, bson.M{"$match": bson.M{"value": bson.M{"$nin": bson.A{nil, ""}}}},
		bson.M{"$group": bson.M{"_id": "$value", "n": bson.M{"$sum": 1}}},
		bson.M{"$group": bson.M{"_id": "$n", "groups": bson.M{"$sum": 1}}},
		bson.M{"$project": bson.M{"records": "$_id", "groups": 1, "_id": 0}},
		bson.M{"$facet": bson.M{
			"list":   bson.A{bson.M{"$sort": bson.M{"records": -1}}, bson.M{"$skip": offset}, bson.M{"$limit": size}},
			"totals": bson.A{bson.M{"$group": bson.M{"_id": nil, "n": bson.M{"$sum": 1}, "groups": bson.M{"$sum": "$groups"}}}},
		}},
	})
	if err != nil {
		return distribution{}, err
	}
	out := distribution{GroupBy: q.GroupBy, List: data.List}
	if len(data.Totals) == 1 {
		out.Total, out.Buckets = data.Totals[0].Groups, data.Totals[0].N
	}
	return out, nil
}

type ledgerQuery struct {
	projectPage
	Filter string `json:"filter,omitempty" jsonschema:"Optional selection: manual, web, registered, unregistered, new or updated."`
}

type recordFlags struct {
	ID         primitive.ObjectID `bson:"_id"`
	Manual     bool               `bson:"manual"`
	Registered bool               `bson:"registered"`
	Web        bool               `bson:"web"`
	Updated    time.Time          `bson:"update_time"`
}

type ledgerEntry struct {
	ID         string `json:"id"`
	Manual     bool   `json:"manual"`
	Registered bool   `json:"registered"`
	Web        bool   `json:"web"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
}

func (v orgRead) ledger(ctx context.Context, q ledgerQuery) (results[ledgerEntry], error) {
	filter := v.owned()
	switch q.Filter {
	case "manual":
		filter["source"] = "import"
	case "web":
		filter["$expr"] = bson.M{"$and": bson.A{scalar("org_id"), siteRecordExpr()}}
	case "new", "updated":
		field := "new"
		if q.Filter == "updated" {
			field = "update"
		}
		filter[field] = true
	case "registered", "unregistered":
		filter["$expr"] = bson.M{"$and": bson.A{scalar("org_id"), bson.M{"$eq": bson.A{v.registeredApp(), q.Filter == "registered"}}}}
	case "":
	default:
		return results[ledgerEntry]{}, denied
	}
	fields := bson.M{"manual": equals("source", "import"), "registered": v.registeredApp(), "web": siteRecordExpr(), "update_time": 1}
	return readPage(ctx, v.db.Collection("asset"), filter, fields, q.paging, func(r recordFlags) (ledgerEntry, error) {
		id, err := objectKey(r.ID)
		return ledgerEntry{ID: id, Manual: r.Manual, Registered: r.Registered, Web: r.Web, UpdatedAt: iso(r.Updated)}, err
	})
}

type ledgerGroup struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Records    int    `json:"records"`
	Registered int    `json:"registered"`
}

type groupQuery struct {
	projectPage
	GroupID string `json:"groupId" jsonschema:"A representative ID returned by list_inventory_groups."`
}

type groupMembers struct {
	Group ledgerGroup `json:"group"`
	List  []string    `json:"list"`
	Total int         `json:"total"`
}

// A global target key can contain an address and can be shared by tenants.
// Group only the authorized rows and expose their first record ID as the handle.
func (v orgRead) groups(ctx context.Context) ([]ledgerGroup, map[string][]string, error) {
	const limit = 5000
	cursor, err := v.db.Collection("asset").Find(ctx, v.owned(), options.Find().
		SetProjection(bson.M{"host": 1, "domain": 1, "business_app": 1}).
		SetSort(bson.M{"_id": 1}).SetLimit(limit+1))
	if err != nil {
		return nil, nil, unavailable
	}
	defer cursor.Close(ctx)
	groups := []ledgerGroup{}
	idx := make(map[string]int)
	members := make(map[string][]string)
	for n := 0; cursor.Next(ctx); n++ {
		var r inventoryRow
		if n == limit || cursor.Decode(&r) != nil || r.ID.IsZero() {
			return nil, nil, unavailable
		}
		kind, value := model.ResolveAssetTarget(r.Host, r.Domain)
		if kind == "" || value == "" {
			continue
		}
		key := model.EncodeTargetID(kind, value)
		index, exists := idx[key]
		if !exists {
			index = len(groups)
			idx[key] = index
			groups = append(groups, ledgerGroup{ID: r.ID.Hex(), Kind: string(kind)})
		}
		group := &groups[index]
		group.Records++
		if r.App != "" && slices.Contains(v.org.BusinessApps, r.App) {
			group.Registered++
		}
		members[group.ID] = append(members[group.ID], r.ID.Hex())
	}
	if cursor.Err() != nil {
		return nil, nil, unavailable
	}
	return groups, members, nil
}

func (v orgRead) listGroups(ctx context.Context, q projectPage) (results[ledgerGroup], error) {
	offset, size, err := q.bounds()
	if err != nil {
		return results[ledgerGroup]{}, err
	}
	rows, _, err := v.groups(ctx)
	n := len(rows)
	return results[ledgerGroup]{List: rows[min(n, offset):min(n, offset+size)], Total: int64(n)}, err
}

func (v orgRead) group(ctx context.Context, q groupQuery) (groupMembers, error) {
	offset, size, err := q.bounds()
	if _, ok := exactID(q.GroupID); !ok || err != nil {
		return groupMembers{}, denied
	}
	groups, members, err := v.groups(ctx)
	if err != nil {
		return groupMembers{}, err
	}
	for _, group := range groups {
		if group.ID == q.GroupID {
			rows := members[group.ID]
			n := len(rows)
			return groupMembers{Group: group, List: rows[min(n, offset):min(n, offset+size)], Total: n}, nil
		}
	}
	return groupMembers{}, denied
}
