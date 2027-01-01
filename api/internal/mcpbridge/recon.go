package mcpbridge

import (
	"context"
	"encoding/json"
	"slices"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Search and chunk preview mirror the console forms: the same platforms,
// the same default page (1 x 50, up to 100 rows) and the native chunk
// configuration. Neither touches organization data or starts a job.
type searchInput struct {
	Platform string `json:"platform"`
	Query    string `json:"query"`
	Page     int    `json:"page,omitempty"`
	PageSize int    `json:"pageSize,omitempty"`
}

type previewInput struct {
	Target             string         `json:"target"`
	Config             map[string]any `json:"config,omitempty"`
	MaxTargetsPerChunk int            `json:"maxTargetsPerChunk,omitempty"`
	MinChunkSize       int            `json:"minChunkSize,omitempty"`
	MaxChunkSize       int            `json:"maxChunkSize,omitempty"`
}

const (
	defaultSearchPage     = 1
	defaultSearchPageSize = 50
	maxSearchPageSize     = 100
)

var searchPlatforms = []string{"fofa", "hunter", "quake"}

func integer(description string, min, max int) map[string]any {
	return map[string]any{"type": "integer", "minimum": min, "maximum": max, "description": description}
}

func searchSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"platform": map[string]any{"type": "string", "enum": searchPlatforms, "description": "Third-party asset search engine configured by the platform."},
			"query":    map[string]any{"type": "string", "minLength": 1, "maxLength": 2048, "description": "Query in the selected platform's own syntax, for example domain=\"example.com\"."},
			"page":     integer("1-based page number. Defaults to 1.", defaultSearchPage, 100000),
			"pageSize": integer("Rows per page. Defaults to 50.", 1, maxSearchPageSize),
		},
		"required":             []string{"platform", "query"},
		"additionalProperties": false,
	}
}

func previewSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"target": map[string]any{"type": "string", "minLength": 1, "maxLength": 32768,
				"description": "Scan targets separated by new lines or commas: hosts, URLs, IP ranges or CIDRs."},
			"config": map[string]any{"type": "object",
				"description": "Optional task configuration object with module switches such as {\"portscan\":{\"enable\":true}}; it only affects the time estimate."},
			"maxTargetsPerChunk": integer("Maximum targets per chunk. Defaults to 30.", 1, 100000),
			"minChunkSize":       integer("Minimum chunk size. Defaults to 10.", 1, 100000),
			"maxChunkSize":       integer("Maximum chunk size. Defaults to 100.", 1, 100000),
		},
		"required":             []string{"target"},
		"additionalProperties": false,
	}
}

func registerRecon(server *mcp.Server, s *service) {
	registerSchema(server, model.MCPSearch,
		"Search FOFA, Hunter or Quake with the platform's configured account. Returns the reported total and the matching hosts, ports, protocols, titles and locations for one page.",
		searchSchema(), s.personal.readSearch)
	registerSchema(server, model.MCPChunkPreview,
		"Estimate how a scan target list splits into worker chunks. Returns target count, chunk count and size, whether a split is needed, estimated seconds, memory and parallel capacity. Creates nothing.",
		previewSchema(), s.personal.readPreview)
}

func (j personalSource) readSearch(ctx context.Context, in searchInput) (jobResult[*types.OnlineSearchResp], []string, error) {
	var out jobResult[*types.OnlineSearchResp]
	if j.search == nil || !slices.Contains(searchPlatforms, in.Platform) || in.Query == "" {
		return out, nil, denied
	}
	// The schema already bounds both values; keep the console defaults for
	// callers that omit paging.
	page, size := max(in.Page, defaultSearchPage), min(max(in.PageSize, 1), maxSearchPageSize)
	if in.PageSize == 0 {
		size = defaultSearchPageSize
	}
	resp, err := j.search(ctx, &types.OnlineSearchReq{Platform: in.Platform, Query: in.Query, Page: page, PageSize: size})
	if err != nil || resp == nil {
		return out, nil, unavailable
	}
	out.Scope, out.Data = "owner", resp
	return out, nil, nil
}

func (j personalSource) readPreview(ctx context.Context, in previewInput) (jobResult[*types.ChunkPreviewResp], []string, error) {
	var out jobResult[*types.ChunkPreviewResp]
	if j.preview == nil || in.Target == "" || slices.ContainsFunc([]int{in.MaxTargetsPerChunk, in.MinChunkSize, in.MaxChunkSize}, func(n int) bool { return n < 0 }) {
		return out, nil, denied
	}
	req := &types.ChunkPreviewReq{Target: in.Target, MaxTargetsPerChunk: in.MaxTargetsPerChunk,
		MinChunkSize: in.MinChunkSize, MaxChunkSize: in.MaxChunkSize}
	if len(in.Config) > 0 {
		raw, err := json.Marshal(in.Config)
		if err != nil {
			return out, nil, denied
		}
		req.Config = string(raw)
	}
	resp, err := j.preview(ctx, req)
	if err != nil || resp == nil {
		return out, nil, unavailable
	}
	out.Scope, out.Data = "owner", resp
	return out, nil, nil
}
