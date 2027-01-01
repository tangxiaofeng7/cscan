package model

import (
	"context"
	"errors"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	LegacyMCPVersion = 1
	MCPGrantVersion  = 2
)

// Snapshots are ceilings. The current account, deployment and service policy
// are checked independently for every request.
type MCPGrant struct {
	Platform     bool     `bson:"platform,omitempty" json:"platform,omitempty"`
	Version      int      `bson:"version" json:"version"`
	Revision     int64    `bson:"revision" json:"revision"`
	Tools        []string `bson:"tools" json:"tools"`
	LegacyOrgIDs []string `bson:"legacy_org_ids,omitempty" json:"-"`
}

func ContainsCredential(s string) bool {
	return strings.Contains(s, PATPrefix) || strings.Contains(s, MCPKeyPrefix)
}

func (g *MCPGrant) Valid() bool {
	if g == nil || g.Revision < 0 || len(g.Tools) == 0 || !validMCPTools(g.Tools) {
		return false
	}
	switch g.Version {
	case MCPGrantVersion:
		return g.LegacyOrgIDs == nil && g.Platform == HasPlatformSummary(g.Tools)
	case LegacyMCPVersion:
		_, err := GrantOrganizations(g.LegacyOrgIDs)
		return !g.Platform && err == nil && slices.Equal(g.Tools, IntersectMCP(g.Tools, LegacyMCPTools()))
	default:
		return false
	}
}

// A damaged or partially migrated MCP record must not become a general API token.
func (t *UserToken) IsMCPCredential() bool {
	return t != nil && (t.MCPGrantFrozen || t.MCPGrant != nil || t.MCPServiceID != "" ||
		len(t.MCPOrgIDs) > 0 || slices.Contains(t.Scopes, MCPScope) || strings.HasPrefix(t.Prefix, MCPKeyPrefix))
}

func (t *UserToken) AcceptsMCPKey(prefix string) bool {
	if t == nil || t.APIGrant != nil || !slices.Equal(t.Scopes, []string{MCPScope}) {
		return false
	}
	g := t.MCPGrant
	switch prefix {
	case MCPKeyPrefix:
		return g.Valid() && g.Version == MCPGrantVersion && t.MCPServiceID == ""
	case PATPrefix:
		// The startup migration runs before the MCP routes are mounted.
		// Missing or damaged snapshots must never inherit a later policy.
		return g.Valid() && g.Version == LegacyMCPVersion
	default:
		return false
	}
}

// IntersectMCP preserves the order of the first set and never returns an alias.
func IntersectMCP(values, ceiling []string) []string {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if slices.Contains(ceiling, v) {
			out = append(out, v)
		}
	}
	return out
}

// LegacyMCPTools is intentionally independent of the evolving tool catalog.
func LegacyMCPTools() []string {
	return []string{
		"list_projects", "list_projects_data", "get_project", "list_tasks", "get_task",
		"get_inventory_summary", "count_assets", "list_assets", "get_asset_detail",
	}
}

func LegacyMCPGrant(cfg MCPConfig, service *MCPService, orgs []string) *MCPGrant {
	grant := &MCPGrant{
		Version: LegacyMCPVersion, Revision: cfg.Revision,
		Tools:        IntersectMCP(cfg.AllowedTools, LegacyMCPTools()),
		LegacyOrgIDs: slices.Clone(orgs),
	}
	// Pausing is reversible. Keep the last release as the upper bound.
	if service != nil {
		if service.Live == nil || !service.Live.Valid() {
			grant.Tools = []string{}
			return grant
		}
		grant.LegacyOrgIDs = IntersectMCP(orgs, service.Live.OrgIDs)
		grant.Tools = IntersectMCP(grant.Tools, service.Live.AllowedTools)
	}
	return grant
}

// FreezeLegacyMCPGrants records the pre-upgrade scope once, including paused
// services and disabled tokens. Missing releases must not become root grants.
func FreezeLegacyMCPGrants(ctx context.Context, db *mongo.Database) error {
	coll := db.Collection("user_tokens")
	// Keep a separate migration marker. If a stored snapshot is lost, a
	// restart must not reconstruct it from a potentially broader live policy.
	filter := bson.M{
		"scopes": bson.A{MCPScope}, "mcp_grant": bson.M{"$exists": false},
		"mcp_grant_frozen": bson.M{"$exists": false},
	}
	cursor, err := coll.Find(ctx, filter, options.Find().SetProjection(bson.M{
		"mcp_org_ids": 1, "mcp_service_id": 1, "prefix": 1,
	}))
	if err != nil {
		return err
	}
	defer cursor.Close(ctx)
	var cfg *MCPConfig
	services := make(map[string]*MCPService)
	for cursor.Next(ctx) {
		var doc UserToken
		if err := cursor.Decode(&doc); err != nil {
			return err
		}
		if strings.HasPrefix(doc.Prefix, MCPKeyPrefix) {
			continue // A broken v2 document is never downgraded.
		}
		if cfg == nil {
			current, err := LoadMCPConfig(ctx, db)
			if errors.Is(err, ErrMCPInvalid) {
				current = MCPConfig{AllowedTools: []string{}}
			} else if err != nil {
				return err
			}
			cfg = &current
		}
		sid := doc.MCPServiceID
		service, cached := services[sid]
		if sid != "" && !cached {
			service, err = ReadMCPService(ctx, db, sid)
			if err != nil && !errors.Is(err, ErrMCPInvalid) {
				return err
			}
			if service == nil {
				service = &MCPService{}
			}
			services[sid] = service
		}
		grant := LegacyMCPGrant(*cfg, service, doc.MCPOrgIDs)
		filter["_id"] = doc.Id
		update := bson.M{"$set": bson.M{"mcp_grant": grant, "mcp_grant_frozen": true}}
		if _, err := coll.UpdateOne(ctx, filter, update); err != nil {
			return err
		}
	}
	return cursor.Err()
}
