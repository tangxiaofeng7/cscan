package mcpbridge

import (
	"context"
	"errors"
	"strings"

	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type projectOption struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

type projectGroup struct {
	projectOption
	Children []projectOption `json:"children"`
}

type projectTree struct {
	List []projectGroup `json:"list"`
}

func (s *service) projectGroups(ctx context.Context, _ struct{}) (projectTree, []string, error) {
	p := caller(ctx)
	group := projectGroup{projectOption: projectOption{Label: "cscan"}, Children: make([]projectOption, 0, len(p.organizations))}
	for _, org := range p.organizations {
		id := org.Id.Hex()
		group.Children = append(group.Children, projectOption{Label: label(org.Name, id), Value: id})
	}
	return projectTree{List: []projectGroup{group}}, p.ids(), nil
}

func (r inventoryRow) targetID() string {
	return model.EncodeTargetID(model.ResolveAssetTarget(r.Host, r.Domain))
}

// Archival is stored on the parent target, not in each individual asset.
// Legacy rows without an associated target retain their existing visibility.
func (s *service) archivedTargets(ctx context.Context, rows []inventoryRow) (map[string]bool, error) {
	if len(rows) == 0 {
		return nil, nil
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.targetID()
	}
	c, err := s.db.Collection("asset_target_meta").Find(ctx,
		bson.M{"_id": bson.M{"$in": ids}, "archived": true}, options.Find().SetProjection(bson.M{"_id": 1}))
	if err != nil {
		return nil, unavailable
	}
	defer c.Close(ctx)
	archived := make(map[string]bool)
	for c.Next(ctx) {
		var parent struct {
			ID string `bson:"_id"`
		}
		if c.Decode(&parent) != nil {
			return nil, unavailable
		}
		archived[parent.ID] = true
	}
	if c.Err() != nil {
		return nil, unavailable
	}
	return archived, nil
}

type countQuery struct {
	Kind   string              `json:"asset_type" jsonschema:"asset, app, subdomain, RootDomain or IPAsset"`
	Filter map[string][]string `json:"filter" jsonschema:"One project ID in project or one exact task label in task"`
}

type assetCount struct {
	Total int `json:"total"`
}

func normalizeKind(kind string) string {
	switch value := strings.ToLower(strings.TrimSpace(kind)); value {
	case "root_domain", "root-domain", "rootdomain":
		return "RootDomain"
	case "ip", "ipasset":
		return "IPAsset"
	default:
		return value
	}
}

func (d disclosure) count(kind string) int {
	switch kind {
	case "asset":
		return len(d.services)
	case "app":
		return len(d.apps)
	case "subdomain":
		return len(d.bindings)
	case "IPAsset":
		return len(d.addresses)
	case "RootDomain":
		return len(d.roots)
	default:
		return 0
	}
}

func (s *service) countAssets(ctx context.Context, in countQuery) (assetCount, []string, error) {
	kind := normalizeKind(in.Kind)
	switch kind {
	case "asset", "app", "subdomain", "RootDomain", "IPAsset":
	default:
		return assetCount{}, nil, denied
	}
	org, task, err := s.selection(ctx, in.Filter)
	if err != nil {
		return assetCount{}, nil, err
	}
	ids := []string{org.Id.Hex()}
	d, err := s.reconcile(ctx, org, task)
	if err != nil {
		return assetCount{}, ids, err
	}
	return assetCount{Total: d.count(kind)}, ids, nil
}

type detailQuery struct {
	Kind string `json:"asset_type" jsonschema:"asset"`
	ID   string `json:"id" jsonschema:"The sourceId of a service returned by list_assets"`
}

func (s *service) assetDetail(ctx context.Context, in detailQuery) (map[string]any, []string, error) {
	id, valid := exactID(in.ID)
	if !valid || normalizeKind(in.Kind) != "asset" || !localInventoryTransport() {
		return nil, nil, denied
	}
	// Resolve only the authorized parent. Never return the stored document
	// directly, even when a caller already knows its ID.
	var parent struct {
		Org string `bson:"org_id"`
	}
	owner := ownedByAny(caller(ctx).ids())
	owner["_id"], owner["source"] = id, "import"
	err := s.db.Collection("asset").FindOne(ctx, owner,
		options.FindOne().SetProjection(bson.M{"org_id": 1, "_id": 0})).Decode(&parent)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil, denied
	}
	if err != nil {
		return nil, nil, unavailable
	}
	d, err := s.disclosure(ctx, map[string][]string{"project": {parent.Org}})
	if err != nil {
		return nil, nil, err
	}
	for _, item := range d.services {
		if item["sourceId"] == in.ID {
			return item, []string{d.orgID}, nil
		}
	}
	return nil, []string{d.orgID}, denied
}
