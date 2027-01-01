package mcpbridge

import (
	"context"
	"strconv"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type surfacePage struct {
	paging
	RecordID optionalID `json:"recordId,omitempty"`
}

type surfaceServiceQuery struct {
	projectInput
	surfacePage
	TaskID     optionalID `json:"taskId,omitempty"`
	StatusCode int        `json:"statusCode,omitempty"`
}

type surfaceTaskQuery struct {
	savedRecordInput
	surfacePage
}

type surfaceDirectoryQuery struct {
	surfaceTaskQuery
	StatusCode int `json:"statusCode,omitempty"`
}

type surfaceFindingQuery struct {
	surfaceTaskQuery
	Severity string `json:"severity,omitempty"`
}

type surfaceVulnerabilityQuery struct {
	surfaceFindingQuery
	Status string `json:"status,omitempty"`
}

// Advertise actual bounds and choices to MCP clients. Omitted filters leave
// the scope unchanged, but an explicit empty value must fail validation.
func surfaceSchema(requireTask bool, fields map[string]any) map[string]any {
	id := func(description string) map[string]any {
		return map[string]any{"type": "string", "pattern": "^[0-9a-f]{24}$", "description": description}
	}
	required := []string{"projectId"}
	fields["projectId"] = id("Authorized organization ID from list_projects.")
	fields["taskId"] = id("Task record ID from list_tasks in this project.")
	fields["recordId"] = id("Return one record with its saved detail fields, using an id from this list. Other filters still apply.")
	fields["pageIndex"] = integer("One-based page number. Default 1.", 1, 10000)
	fields["pageSize"] = integer("Rows per page. Default 20.", 1, 100)
	if requireTask {
		required = append(required, "taskId")
		fields["assetId"] = id("Service ID from list_surface_services for the same project and task.")
	}
	return map[string]any{"type": "object", "properties": fields, "required": required, "additionalProperties": false}
}

func (surfaceServiceQuery) inputSchema() map[string]any {
	return surfaceSchema(false, map[string]any{"statusCode": integer("HTTP status code.", 100, 599)})
}

func (surfaceDirectoryQuery) inputSchema() map[string]any {
	return surfaceSchema(true, map[string]any{"statusCode": integer("HTTP status code.", 100, 599)})
}

func findingFilters() map[string]any {
	return map[string]any{"severity": map[string]any{"type": "string",
		"enum": []string{"critical", "high", "medium", "low", "info", "unknown"}}}
}

func (surfaceFindingQuery) inputSchema() map[string]any {
	return surfaceSchema(true, findingFilters())
}

func (surfaceVulnerabilityQuery) inputSchema() map[string]any {
	fields := findingFilters()
	fields["status"] = map[string]any{"type": "string", "description": "Effective disposition.",
		"enum": []string{model.VulStatusOpen, model.VulStatusFixed, model.VulStatusIgnored,
			model.VulStatusFalsePositive, model.VulStatusAccepted, model.VulStatusDeferred}}
	return surfaceSchema(true, fields)
}

// Apply record and tab filters in addition to the authorized scope. The same
// predicate drives both the count and the page, even for a single record.
func (q surfacePage) filter(scope, criteria bson.M) (bson.M, error) {
	if q.RecordID != "" {
		id, ok := exactID(string(q.RecordID))
		if !ok {
			return nil, denied
		}
		criteria["_id"] = id
	}
	if len(criteria) == 0 {
		return scope, nil
	}
	return bson.M{"$and": bson.A{scope, criteria}}, nil
}

func (q surfaceTaskQuery) records(ctx context.Context, v taskRead, key string, criteria bson.M) (bson.M, error) {
	asset, err := v.savedRecordFilter(ctx, q.AssetID)
	if err != nil {
		return nil, err
	}
	return q.filter(v.savedRecords(key, asset), criteria)
}

// A page with screenshots or extracted results can exceed the BSON limit
// for a single $facet document. As in the console, count and stream rows
// using the same scoped predicate, including on exact detail reads.
func surfaceRows[D, R any](ctx context.Context, c *mongo.Collection, filter, fields bson.M, q paging, row func(D) (R, error)) (results[R], error) {
	var empty results[R]
	offset, size, err := q.bounds()
	if err != nil {
		return empty, err
	}
	total, err := c.CountDocuments(ctx, filter)
	if err != nil {
		return empty, unavailable
	}
	out := results[R]{Total: total, List: make([]R, 0, size)}
	if int64(offset) >= total {
		return out, nil
	}
	cur, err := c.Find(ctx, filter, options.Find().SetProjection(fields).
		SetSort(bson.D{{Key: "_id", Value: -1}}).SetSkip(int64(offset)).SetLimit(int64(size)))
	if err != nil {
		return empty, unavailable
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var d D
		if cur.Decode(&d) != nil {
			return empty, unavailable
		}
		item, err := row(d)
		if err != nil {
			return empty, err
		}
		out.List = append(out.List, item)
	}
	if cur.Err() != nil {
		return empty, unavailable
	}
	return out, nil
}

// Keep the original MCP timestamps alongside the console's business fields.
// Only typed response DTOs are returned, never a raw database document.
type surfaceTimes struct {
	CreatedAt string `json:"createdAt,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// Enforce detail scope again when building the response, independently of
// which fields the database returned.
func (q surfacePage) row(id primitive.ObjectID, created, updated time.Time) (surfaceTimes, error) {
	key, err := objectKey(id)
	if err != nil || (q.RecordID != "" && string(q.RecordID) != key) {
		return surfaceTimes{}, denied
	}
	return surfaceTimes{CreatedAt: iso(created), UpdatedAt: iso(updated)}, nil
}

type surfaceService struct {
	types.AssetInventoryItem
	surfaceTimes
	Authority   string  `json:"authority"`
	IsHTTP      bool    `json:"isHttp"`
	HTTPStatus  string  `json:"httpStatus,omitempty"`
	Source      string  `json:"source,omitempty"`
	BusinessApp string  `json:"businessApp,omitempty"`
	Memo        string  `json:"memo,omitempty"`
	Manual      bool    `json:"manual"`
	Registered  bool    `json:"registered"`
	RiskLevel   string  `json:"riskLevel"`
	RiskScore   float64 `json:"riskScore"`
	IsNew       bool    `json:"isNew"`
	IsUpdated   bool    `json:"isUpdated"`
}

func (v orgRead) surfaceServices(ctx context.Context, q surfaceServiceQuery) (results[surfaceService], error) {
	criteria := bson.M{}
	if q.StatusCode != 0 {
		if !validHTTPStatus(q.StatusCode) {
			return results[surfaceService]{}, denied
		}
		criteria["status"] = strconv.Itoa(q.StatusCode)
	}
	read := func(scope bson.M) (results[surfaceService], error) {
		filter, err := q.filter(scope, criteria)
		if err != nil {
			return results[surfaceService]{}, err
		}

		fields := bson.M{
			"authority": 1, "host": 1, "port": 1, "ip": 1, "domain": 1, "cname": 1, "title": 1,
			"service": 1, "is_http": 1, "status": 1, "source": 1, "business_app": 1, "memo": 1,
			"labels": 1, "app": 1, "icon_hash": 1, "icon_hash_bytes": 1, "screenshot": 1,
			"registered": v.registeredApp(), "risk_score": 1, "risk_level": 1, "new": 1, "update": 1,
			"create_time": 1, "update_time": 1,
		}
		if q.RecordID != "" {
			fields["header"], fields["body"], fields["banner"] = 1, 1, 1
		}
		return surfaceRows(ctx, v.db.Collection("asset"), filter, fields, q.paging, q.serviceRow)
	}
	if q.TaskID == "" {
		return read(v.owned())
	}
	return withTask(ctx, v, string(q.TaskID), func(task taskRead) (results[surfaceService], error) {
		page, err := read(task.linkedAssets())
		if err != nil || len(page.List) == 0 {
			return page, err
		}
		// Certificates belong to a task. Never join on host and port alone,
		// including when the same service exists in another organization.
		items := make([]*types.AssetInventoryItem, len(page.List))
		for i := range page.List {
			items[i] = &page.List[i].AssetInventoryItem
		}
		if err := logic.AttachInventoryTLSSummaries(ctx, model.NewCertModel(v.db), items, task.records("task_id")); err != nil {
			return results[surfaceService]{}, unavailable
		}
		return page, nil
	})
}

type storedService struct {
	model.Asset `bson:",inline"`
	Registered  bool `bson:"registered"`
}

func validHTTPStatus(code int) bool { return code >= 100 && code <= 599 }

func (q surfacePage) serviceRow(r storedService) (surfaceService, error) {
	record, err := q.row(r.Id, r.CreateTime, r.UpdateTime)
	if err != nil {
		return surfaceService{}, err
	}
	item := logic.AssetInventoryItem(r.Asset)
	if q.RecordID == "" {
		item.HttpHeader, item.HttpBody, item.Banner = "", "", ""
	}
	if r.CreateTime.IsZero() {
		item.FirstSeen = ""
	}
	if r.UpdateTime.IsZero() {
		item.LastUpdated, item.LastUpdatedFull = "", ""
	}
	return surfaceService{
		AssetInventoryItem: item, surfaceTimes: record, Authority: r.Authority, IsHTTP: r.IsHTTP, HTTPStatus: r.HttpStatus,
		Source: r.Source, BusinessApp: r.BusinessApp, Memo: r.Memo, Manual: r.Source == "import", Registered: r.Registered,
		IsNew: r.IsNewAsset, IsUpdated: r.IsUpdated, RiskLevel: r.RiskLevel, RiskScore: r.RiskScore,
	}, nil
}

type surfaceDirectory struct {
	types.DirScanResult
	surfaceTimes
	ScannedAt string `json:"scannedAt,omitempty"`
}

func (v taskRead) surfaceDirectories(ctx context.Context, q surfaceDirectoryQuery) (results[surfaceDirectory], error) {
	criteria := bson.M{}
	if q.StatusCode != 0 {
		if !validHTTPStatus(q.StatusCode) {
			return results[surfaceDirectory]{}, denied
		}
		criteria["status_code"] = q.StatusCode
	}
	filter, err := q.records(ctx, v, "main_task_id", criteria)
	if err != nil {
		return results[surfaceDirectory]{}, err
	}

	fields := bson.M{
		"main_task_id": 1, "authority": 1, "host": 1, "port": 1, "url": 1, "path": 1, "title": 1, "redirect_url": 1,
		"status_code": 1, "content_type": 1, "content_length": 1, "content_words": 1, "content_lines": 1, "duration": 1,
		"scan_time": 1, "create_time": 1, "update_time": 1, "version": 1,
	}
	if q.RecordID != "" {
		fields["request"], fields["response"] = 1, 1
	}
	return surfaceRows(ctx, v.db.Collection("dirscan_result"), filter, fields, q.paging, q.directoryRow)
}

func (q surfacePage) directoryRow(r model.DirScanResult) (surfaceDirectory, error) {
	record, err := q.row(r.Id, r.CreateTime, r.UpdateTime)
	if err != nil {
		return surfaceDirectory{}, err
	}
	item := logic.DirectoryItem(&r)
	item.Version = r.Version
	if q.RecordID != "" {
		item.Request, item.Response = r.Request, r.Response
	}
	scanned := r.ScanTime
	if scanned.IsZero() {
		scanned = r.CreateTime
	}
	return surfaceDirectory{DirScanResult: *item, surfaceTimes: record, ScannedAt: iso(scanned)}, nil
}

type surfaceJSFinding struct {
	types.JSFinderResult
	surfaceTimes
	ExtractedCount int `json:"extractedCount"`
}

func (v taskRead) surfaceJS(ctx context.Context, q surfaceFindingQuery) (results[surfaceJSFinding], error) {
	return v.scriptFindings(ctx, q, false)
}

func (v taskRead) surfaceSensitive(ctx context.Context, q surfaceFindingQuery) (results[surfaceJSFinding], error) {
	return v.scriptFindings(ctx, q, true)
}

func (q surfaceFindingQuery) findingFilter(ctx context.Context, v taskRead, key string, criteria bson.M) (bson.M, error) {
	if q.Severity != "" {
		if model.NormalizeVulSeverity(q.Severity) != q.Severity {
			return nil, denied
		}
		severity := bson.M{"$eq": bson.A{model.NormalizedVulSeverityExpr(), q.Severity}}
		if existing, ok := criteria["$expr"]; ok {
			criteria["$expr"] = bson.M{"$and": bson.A{existing, severity}}
		} else {
			criteria["$expr"] = severity
		}
	}
	return q.records(ctx, v, key, criteria)
}

func (v taskRead) scriptFindings(ctx context.Context, q surfaceFindingQuery, sensitive bool) (results[surfaceJSFinding], error) {
	criteria := bson.M{}
	if sensitive {
		criteria = model.SensitiveJSFilter()
	}
	filter, err := q.findingFilter(ctx, v, "main_task_id", criteria)
	if err != nil {
		return results[surfaceJSFinding]{}, err
	}

	fields := bson.M{
		"main_task_id": 1, "task_name": 1, "authority": 1, "host": 1, "port": 1, "url": 1,
		"vul_name": 1, "matcher_name": 1, "result": 1, "severity": 1,
		"tags": arrayOrEmpty("tags"), "extracted_results": arrayOrEmpty("extracted_results"),
		"create_time": 1, "update_time": 1,
	}
	if q.RecordID != "" {
		fields["request"], fields["response"], fields["curl_command"] = 1, 1, 1
	}
	return surfaceRows(ctx, v.db.Collection("jsfinder"), filter, fields, q.paging, q.scriptRow)
}

func (q surfacePage) scriptRow(r model.JSFinderResult) (surfaceJSFinding, error) {
	record, err := q.row(r.Id, r.CreateTime, r.UpdateTime)
	if err != nil {
		return surfaceJSFinding{}, err
	}
	item := logic.JSFinderItem(&r)
	if q.RecordID == "" {
		item.Request, item.Response, item.CurlCommand = "", "", ""
	}
	return surfaceJSFinding{JSFinderResult: *item, surfaceTimes: record, ExtractedCount: len(r.ExtractedResults)}, nil
}

type surfaceVulnerability struct {
	types.VulDetail
	surfaceTimes
	IsRisk           bool     `json:"isRisk"`
	RiskSource       string   `json:"riskSource,omitempty"`
	MatcherName      string   `json:"matcherName,omitempty"`
	ExtractedResults []string `json:"extractedResults,omitempty"`
	VerifyPending    bool     `json:"verifyPending"`
	FirstSeenAt      string   `json:"firstSeenAt,omitempty"`
	LastSeenAt       string   `json:"lastSeenAt,omitempty"`
}

func (v taskRead) surfaceVulnerabilities(ctx context.Context, q surfaceVulnerabilityQuery) (results[surfaceVulnerability], error) {
	now := time.Now()
	criteria := bson.M{}
	switch q.Status {
	case "":
	case model.VulStatusOpen, model.VulStatusFixed, model.VulStatusIgnored,
		model.VulStatusFalsePositive, model.VulStatusAccepted, model.VulStatusDeferred:
		criteria["$expr"] = bson.M{"$eq": bson.A{model.EffectiveVulStatusExpr(now), q.Status}}
	default:
		return results[surfaceVulnerability]{}, denied
	}
	filter, err := q.findingFilter(ctx, v, "task_id", criteria)
	if err != nil {
		return results[surfaceVulnerability]{}, err
	}

	fields := bson.M{
		"authority": 1, "host": 1, "port": 1, "url": 1, "pocfile": 1, "source": 1, "severity": 1, "result": 1, "vul_name": 1, "tags": 1,
		"status": 1, "disposition": 1, "is_risk": 1, "risk_source": 1, "matcher_name": 1, "extracted_results": 1,
		"cve_id": 1, "cwe_id": 1, "cvss_score": 1, "remediation": 1, "references": 1, "scan_count": 1,
		"verify_pending": 1, "fixed_at": 1, "last_verified_at": 1, "fix_confirm_source": 1,
		"reverify_status": 1, "reverify_conclusion": 1, "reverify_at": 1, "reverify_by": 1, "reverify_message": 1,
		"first_seen_time": 1, "last_seen_time": 1, "create_time": 1, "update_time": 1,
	}
	if q.RecordID != "" {
		fields["request"], fields["response"], fields["curl_command"], fields["response_truncated"] = 1, 1, 1, 1
	}
	return surfaceRows(ctx, v.db.Collection("vul"), filter, fields, q.paging, func(r model.Vul) (surfaceVulnerability, error) {
		return q.vulnerabilityRow(r, now)
	})
}

func (q surfacePage) vulnerabilityRow(r model.Vul, now time.Time) (surfaceVulnerability, error) {
	record, err := q.row(r.Id, r.CreateTime, r.UpdateTime)
	if err != nil {
		return surfaceVulnerability{}, err
	}
	item := logic.VulnerabilityItem(&r, now)
	if q.RecordID == "" {
		item.Evidence = nil
	}
	item.CreateTime, item.UpdateTime = record.CreatedAt, record.UpdatedAt
	item.FirstSeenTime, item.LastSeenTime = iso(r.FirstSeenTime), iso(r.LastSeenTime)
	item.LastVerifiedAt, item.ReverifyAt = iso(r.LastVerifiedAt), iso(r.ReverifyAt)
	item.FixedAt = ""
	if item.Status == model.VulStatusFixed {
		item.FixedAt = iso(r.FixedAt)
	}
	return surfaceVulnerability{
		VulDetail: *item, surfaceTimes: record, IsRisk: r.IsRisk, RiskSource: r.RiskSource,
		MatcherName: r.MatcherName, ExtractedResults: r.ExtractedResults, VerifyPending: r.VerifyPending,
		FirstSeenAt: item.FirstSeenTime, LastSeenAt: item.LastSeenTime,
	}, nil
}
