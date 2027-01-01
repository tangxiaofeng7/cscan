package model

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var (
	ErrMCPConflict = errors.New("MCP configuration revision conflict")
	ErrMCPInvalid  = errors.New("invalid MCP configuration")
)

type MCPConfig struct {
	Enabled      bool     `bson:"enabled" json:"enabled"`
	AllowedTools []string `bson:"allowed_tools" json:"allowedTools"`
	Revision     int64    `bson:"revision" json:"revision"`
	UpdatedAt    int64    `bson:"updated_at" json:"updatedAt"`
	UpdatedBy    string   `bson:"updated_by" json:"updatedBy"`
}

type MCPToolGroup struct {
	ID       string   `json:"id"`
	Tools    []string `json:"tools"`
	Platform bool     `json:"platform,omitempty"`
	Personal bool     `json:"personal,omitempty"`
}

func MCPToolGroups() []MCPToolGroup {
	return []MCPToolGroup{
		{ID: "projects", Tools: []string{"list_projects", "list_projects_data", "get_project"}},
		{ID: "tasks", Tools: []string{"list_tasks", "get_task"}},
		{ID: "statistics", Tools: []string{"get_inventory_summary", "count_assets"}},
		{ID: "inventory", Tools: []string{"list_assets", "get_asset_detail"}},
		{ID: "surface", Tools: []string{
			"list_surface_services", "list_surface_directories", "list_surface_js",
			"list_surface_sensitive_info", "list_surface_vulnerabilities",
		}},
		{ID: "ledger", Tools: []string{
			"get_inventory_quality", "get_asset_distribution", "list_inventory_records",
			"list_inventory_groups", "get_inventory_group", "get_media_summary",
		}},
		{ID: "changes", Tools: []string{"list_asset_history", "compare_asset_versions", "list_change_events"}},
		{ID: "operations", Tools: []string{
			"get_task_statistics", "get_task_progress", "get_task_log_totals", "list_schedules", "get_schedule",
		}},
		{ID: "certificates", Tools: []string{"list_certificate_validity", "get_certificate_validity", "get_certificate_alerts"}},
		{ID: "remediation", Tools: []string{
			"get_remediation_summary", "list_remediation_records", "get_remediation_record",
			"get_record_coverage", "list_review_records", "get_review_record",
		}},
		{ID: "reporting", Tools: []string{"get_project_activity", "list_report_versions", "get_report_summary", "get_period_summary"}},
		{ID: "platform", Platform: true, Tools: []string{
			"get_platform_health", "get_policy_status", "get_notification_status", "get_integration_status",
			"get_template_totals", "get_dictionary_totals", "get_rule_totals", "get_classification_totals",
			"list_catalog_revisions", "get_catalog_revision",
		}},
		{ID: "jobs", Personal: true, Tools: MCPJobTools()},
		{ID: "recon", Personal: true, Tools: MCPReconTools()},
	}
}

const (
	MCPBatchProgress    = "get_fingerprint_batch_progress"
	MCPBatchResult      = "get_fingerprint_batch_result"
	MCPValidationResult = "get_validation_result"
	MCPSearch           = "search_external_assets"
	MCPChunkPreview     = "preview_task_chunks"
)

// Personal jobs have an authenticated creator but no trustworthy project ID.
func MCPJobTools() []string {
	return []string{MCPBatchProgress, MCPBatchResult, MCPValidationResult}
}

// Holder-level operations that use platform configuration or local computation
// instead of organization data. No project ID applies to them.
func MCPReconTools() []string {
	return []string{MCPSearch, MCPChunkPreview}
}

func MCPPersonalTools() []string {
	return append(MCPJobTools(), MCPReconTools()...)
}

func IsPersonalTool(name string) bool {
	return slices.Contains(MCPPersonalTools(), name)
}

// Only remove retired names from a stored allowlist. They never authorize a
// different tool, even if a previous deployment enabled all five counters or
// the receipt-only projections that the full results replaced.
func retiredTool(name string) bool {
	switch name {
	case "get_external_search_usage", "get_task_preview_usage", "get_batch_progress_usage",
		"get_batch_result_usage", "get_validation_result_usage",
		"get_fingerprint_batch_receipt", "get_validation_receipt":
		return true
	}
	return false
}

// Platform summaries are a separate explicit delegation. They never contain
// rows belonging to another organization or the contents of a configuration.
func HasPlatformSummary(names []string) bool {
	for _, group := range MCPToolGroups() {
		if group.Platform && slices.ContainsFunc(names, func(name string) bool {
			return slices.Contains(group.Tools, name)
		}) {
			return true
		}
	}
	return false
}

func MCPTools() []string {
	var tools []string
	for _, group := range MCPToolGroups() {
		tools = append(tools, group.Tools...)
	}
	return tools
}

func validMCPTools(names []string) bool {
	all := MCPTools()
	if names == nil || len(names) > len(all) ||
		(slices.Contains(names, "get_asset_detail") && !slices.Contains(names, "list_assets")) {
		return false
	}
	for i, name := range names {
		if !slices.Contains(all, name) || slices.Contains(names[:i], name) {
			return false
		}
	}
	return true
}

func LoadMCPConfig(ctx context.Context, db *mongo.Database) (MCPConfig, error) {
	var cfg MCPConfig
	err := db.Collection("mcp_config").FindOne(ctx, bson.M{"_id": "global"}).Decode(&cfg)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return MCPConfig{Enabled: true, AllowedTools: LegacyMCPTools()}, nil
	}
	if err != nil {
		return MCPConfig{}, err
	}
	// Only a missing document gets defaults. Never expand a damaged or empty grant.
	cfg.AllowedTools = slices.DeleteFunc(cfg.AllowedTools, retiredTool)
	if cfg.Revision < 1 || !validMCPTools(cfg.AllowedTools) {
		return MCPConfig{}, ErrMCPInvalid
	}
	return cfg, nil
}

func SaveMCPConfig(ctx context.Context, db *mongo.Database, cfg MCPConfig, actor string) (MCPConfig, error) {
	if cfg.Revision < 0 || cfg.Revision == math.MaxInt64 || !validMCPTools(cfg.AllowedTools) || strings.TrimSpace(actor) == "" {
		return MCPConfig{}, ErrMCPInvalid
	}
	next := MCPConfig{
		Enabled: cfg.Enabled, AllowedTools: slices.Clone(cfg.AllowedTools),
		Revision: cfg.Revision + 1, UpdatedAt: time.Now().Unix(), UpdatedBy: actor,
	}
	// The singleton _id also guards against simultaneous first writes.
	result, err := db.Collection("mcp_config").UpdateOne(ctx,
		bson.M{"_id": "global", "revision": cfg.Revision}, bson.M{"$set": next},
		options.Update().SetUpsert(cfg.Revision == 0))
	if mongo.IsDuplicateKeyError(err) || (err == nil && result.MatchedCount == 0 && result.UpsertedCount == 0) {
		return MCPConfig{}, ErrMCPConflict
	}
	if err != nil {
		return MCPConfig{}, err
	}
	return next, nil
}

type MCPAudit struct {
	ServiceID    string             `bson:"service_id,omitempty" json:"serviceId,omitempty"`
	Version      int64              `bson:"version,omitempty" json:"version,omitempty"`
	ID           primitive.ObjectID `bson:"_id" json:"id"`
	At           int64              `bson:"at" json:"at"`
	Action       string             `bson:"action" json:"action"`
	Outcome      string             `bson:"outcome" json:"outcome"`
	Reason       string             `bson:"reason,omitempty" json:"reason,omitempty"`
	ActorId      string             `bson:"actor_id" json:"actorId"`
	TokenId      string             `bson:"token_id" json:"tokenId"`
	ClientName   string             `bson:"client_name" json:"clientName"`
	IP           string             `bson:"ip" json:"ip"`
	OrgIDs       []string           `bson:"org_ids" json:"orgIds"`
	Enabled      *bool              `bson:"enabled,omitempty" json:"enabled,omitempty"`
	AllowedTools []string           `bson:"allowed_tools,omitempty" json:"allowedTools,omitempty"`
}

func EnsureMCPIndexes(ctx context.Context, db *mongo.Database) error {
	// MongoDB TTL requires a BSON date. The API's at field is instead Unix seconds.
	_, err := db.Collection("mcp_audit").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "created_at", Value: 1}}, Options: options.Index().SetExpireAfterSeconds(90 * 24 * 60 * 60)},
		{Keys: bson.D{{Key: "at", Value: -1}, {Key: "_id", Value: -1}}},
		{Keys: bson.D{{Key: "service_id", Value: 1}, {Key: "at", Value: -1}, {Key: "_id", Value: -1}},
			Options: options.Index().SetPartialFilterExpression(bson.M{"service_id": bson.M{"$exists": true}})},
	})
	if err != nil {
		return err
	}
	_, err = db.Collection(MCPServices).Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "owner_id", Value: 1}, {Key: "update_time", Value: -1}, {Key: "_id", Value: -1}}},
		{Keys: bson.D{{Key: "update_time", Value: -1}, {Key: "_id", Value: -1}}},
	})
	if err != nil {
		return err
	}
	_, err = db.Collection("user_tokens").Indexes().CreateOne(ctx, mongo.IndexModel{
		Keys:    bson.D{{Key: "mcp_service_id", Value: 1}, {Key: "create_time", Value: -1}, {Key: "_id", Value: -1}},
		Options: options.Index().SetPartialFilterExpression(bson.M{"mcp_service_id": bson.M{"$exists": true}}),
	})
	return err
}

func mcpAuditID(raw string) string {
	if id, err := primitive.ObjectIDFromHex(raw); err == nil && !id.IsZero() {
		return id.Hex()
	}
	return ""
}

// MCPAuditClientName applies the same privacy rule to new events and historical audit pages.
func MCPAuditClientName(name string) string {
	if len(name) > 256 || strings.IndexFunc(name, unicode.IsControl) >= 0 || PrivateSetting(name) {
		return ""
	}
	return name
}

func cleanMCPAudit(event MCPAudit) MCPAudit {
	switch event.Action {
	case "config", "auth", "client.create", "client.enable", "client.disable", "client.scope":
	case "service.save", "service.publish", "service.pause", "service.resume", "service.rollback":
	default:
		if !slices.Contains(MCPTools(), event.Action) {
			event.Action = "unknown"
		}
	}
	switch event.Outcome {
	case "success", "denied", "error":
	default:
		event.Outcome = "error"
	}
	switch {
	case event.Action == "client.disable" && (event.Reason == "password.change" || event.Reason == "password.reset"):
	case event.Outcome == "denied" && slices.Contains(MCPTools(), event.Action) &&
		(event.Reason == "grant" || event.Reason == "transport" || event.Reason == "resource"):
	default:
		event.Reason = ""
	}
	if (event.Action != "config" && !strings.HasPrefix(event.Action, "service.")) || !validMCPTools(event.AllowedTools) {
		event.Enabled, event.AllowedTools = nil, nil
	}
	event.ServiceID = mcpAuditID(event.ServiceID)
	if event.ServiceID == "" || event.Version < 0 {
		event.Version = 0
	}
	event.ActorId, event.TokenId = mcpAuditID(event.ActorId), mcpAuditID(event.TokenId)
	if _, err := MCPOrganizations(event.OrgIDs); err != nil {
		event.OrgIDs = []string{}
	}
	if addr, err := netip.ParseAddr(event.IP); err == nil {
		event.IP = addr.Unmap().WithZone("").String()
	} else {
		event.IP = ""
	}
	event.ClientName = MCPAuditClientName(event.ClientName)
	return event
}

func RecordMCPAudit(ctx context.Context, db *mongo.Database, event MCPAudit) {
	if db == nil {
		slog.Warn("cscan.mcp.audit", "outcome", "store unavailable")
		return
	}
	now := time.Now()
	event.ID, event.At = primitive.NewObjectID(), now.Unix()
	row := struct {
		MCPAudit  `bson:",inline"`
		CreatedAt time.Time `bson:"created_at"`
	}{cleanMCPAudit(event), now}
	// A disconnect must not cancel the record, nor should a slow store block indefinitely.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	if _, err := db.Collection("mcp_audit").InsertOne(ctx, row); err != nil {
		slog.Warn("cscan.mcp.audit", "outcome", "write failed")
	}
}
