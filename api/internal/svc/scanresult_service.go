package svc

import (
	"context"
	"fmt"
	"time"

	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// ScanResultService provides unified access to scan results
type ScanResultService struct {
	db *mongo.Database
}

// cloneBSONFilter returns a shallow copy of a bson.M map.
func cloneBSONFilter(src bson.M) bson.M {
	dst := bson.M{}
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// NewScanResultService creates a new ScanResultService
func NewScanResultService(db *mongo.Database) *ScanResultService {
	return &ScanResultService{
		db: db,
	}
}

// ==================== Request/Response Types ====================

// GetDirScanResultsReq represents a request to get directory scan results
type GetDirScanResultsReq struct {
	Authority string
	Host      string
	Port      int
	Limit     int
	Offset    int
}

// GetDirScanResultsResp represents the response with directory scan results
type GetDirScanResultsResp struct {
	Results  []model.DirScanResult
	Total    int64
	ScanTime time.Time
}

// GetVulnScanResultsReq represents a request to get vulnerability scan results
type GetVulnScanResultsReq struct {
	Authority string
	Host      string
	Port      int
	Limit     int
	Offset    int
}

// GetVulnScanResultsResp represents the response with vulnerability scan results
type GetVulnScanResultsResp struct {
	Results  []model.ScanResult
	Total    int64
	ScanTime time.Time
}

// GetScanResultSummaryReq represents a request to get scan result summaries
type GetScanResultSummaryReq struct {
	AssetIds []string
}

// GetScanResultSummaryResp represents the response with scan result summaries
type GetScanResultSummaryResp struct {
	Summaries map[string]ScanResultSummary
}

// ScanResultSummary represents aggregated scan result information for an asset
type ScanResultSummary struct {
	AssetId       string
	DirScanCount  int64
	VulnScanCount int64
	HighRiskCount int64
	LastScanTime  time.Time
}

// ==================== Service Methods ====================

// Legacy rows may omit the authority. A different recorded authority must
// never be treated as a missing one just because host and port match.
func storedAssetSelection(ctx context.Context, coll *mongo.Collection, authority, host string, port int) (bson.M, int64, error) {
	filter := bson.M{"host": host, "port": port}
	if authority != "" {
		filter["authority"] = authority
		total, err := coll.CountDocuments(ctx, filter)
		if err != nil || total > 0 {
			return filter, total, err
		}
	}
	filter["authority"] = bson.M{"$in": bson.A{"", nil}}
	total, err := coll.CountDocuments(ctx, filter)
	return filter, total, err
}

// Offset is a document index, not a page number. Project only the fields
// needed by the view and use _id as a tie-breaker for equal timestamps.
func storedAssetPage[T any](ctx context.Context, coll *mongo.Collection, filter, projection bson.M, offset, limit, fallback int) ([]T, error) {
	if limit <= 0 {
		limit = fallback
	}
	opts := options.Find().SetProjection(projection).
		SetSort(bson.D{{Key: "scan_time", Value: -1}, {Key: "_id", Value: -1}}).
		SetSkip(int64(max(0, offset))).SetLimit(int64(min(limit, 100)))
	cursor, err := coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	defer cursor.Close(ctx)
	var rows []T
	if err := cursor.All(ctx, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// GetDirScanResults retrieves directory scan results for an asset
// Uses authority + host + port for association
// Falls back to host + port if authority is missing
func (s *ScanResultService) GetDirScanResults(ctx context.Context, req *GetDirScanResultsReq) (*GetDirScanResultsResp, error) {
	dirScanModel := model.NewDirScanResultModel(s.db)

	filter, total, err := storedAssetSelection(ctx, dirScanModel.Collection(), req.Authority, req.Host, req.Port)
	if err != nil {
		return nil, err
	}

	projection := bson.M{
		"url": 1, "path": 1, "status_code": 1, "content_length": 1, "content_type": 1,
		"title": 1, "redirect_url": 1, "scan_time": 1, "create_time": 1, "version": 1,
	}
	results, err := storedAssetPage[model.DirScanResult](ctx, dirScanModel.Collection(), filter, projection, req.Offset, req.Limit, defaultDirPageSize)
	if err != nil {
		return nil, err
	}

	// Normalize legacy data: apply defaults for missing fields
	for i := range results {
		normalizeDirScanResult(&results[i])
	}

	// Determine the most recent scan time
	var scanTime time.Time
	if len(results) > 0 && !results[0].ScanTime.IsZero() {
		scanTime = results[0].ScanTime
	}

	return &GetDirScanResultsResp{
		Results:  results,
		Total:    total,
		ScanTime: scanTime,
	}, nil
}

// GetVulnScanResults retrieves vulnerability scan results for an asset
// Uses authority + host + port for association
// Falls back to host + port if authority is missing
func (s *ScanResultService) GetVulnScanResults(ctx context.Context, req *GetVulnScanResultsReq) (*GetVulnScanResultsResp, error) {
	scanResultModel := model.NewScanResultModel(s.db)

	filter, total, err := storedAssetSelection(ctx, scanResultModel.Coll, req.Authority, req.Host, req.Port)
	if err != nil {
		return nil, err
	}

	projection := bson.M{
		"scan_time": 1, "completed": 1, "create_time": 1, "version": 1,
		"findings.id": 1, "findings.title": 1, "findings.severity": 1, "findings.description": 1,
		"findings.risk_score": 1, "findings.metadata.cve": 1, "findings.discovered": 1,
	}
	results, err := storedAssetPage[model.ScanResult](ctx, scanResultModel.Coll, filter, projection, req.Offset, req.Limit, defaultVulnPageSize)
	if err != nil {
		return nil, err
	}

	// Normalize legacy data: apply defaults for missing fields
	for i := range results {
		normalizeVulnScanResult(&results[i])
	}

	// Determine the most recent scan time
	var scanTime time.Time
	if len(results) > 0 && !results[0].ScanTime.IsZero() {
		scanTime = results[0].ScanTime
	}

	return &GetVulnScanResultsResp{
		Results:  results,
		Total:    total,
		ScanTime: scanTime,
	}, nil
}

// GetScanResultSummary retrieves aggregated scan result summaries for multiple assets
// This is optimized for batch queries to support asset inventory views
func (s *ScanResultService) GetScanResultSummary(ctx context.Context, req *GetScanResultSummaryReq) (*GetScanResultSummaryResp, error) {
	summaries := make(map[string]ScanResultSummary)

	// Get asset model to fetch asset details
	assetModel := model.NewAssetModel(s.db)
	dirScanModel := model.NewDirScanResultModel(s.db)
	scanResultModel := model.NewScanResultModel(s.db)

	// For each asset ID, fetch and aggregate scan results
	for _, assetId := range req.AssetIds {
		// Fetch asset to get authority, host, port
		asset, err := assetModel.FindById(ctx, assetId)
		if err != nil {
			return nil, err
		}
		if asset == nil {
			// Skip assets that don't exist
			continue
		}

		dirFilter, dirs, err := storedAssetSelection(ctx, dirScanModel.Collection(), asset.Authority, asset.Host, asset.Port)
		if err != nil {
			return nil, err
		}
		vulnFilter, vulns, err := storedAssetSelection(ctx, scanResultModel.Coll, asset.Authority, asset.Host, asset.Port)
		if err != nil {
			return nil, err
		}

		summary := ScanResultSummary{AssetId: assetId, DirScanCount: dirs, VulnScanCount: vulns}
		highRiskFilter := cloneBSONFilter(vulnFilter)
		highRiskFilter["risk_score"] = bson.M{"$gte": 7.0}
		summary.HighRiskCount, err = scanResultModel.Count(ctx, highRiskFilter)
		if err != nil {
			return nil, err
		}

		// Timestamps alone suffice. Never fetch request bodies or evidence for the summary.
		type timestamp struct {
			At time.Time `bson:"scan_time"`
		}
		for _, source := range []struct {
			coll   *mongo.Collection
			filter bson.M
		}{{dirScanModel.Collection(), dirFilter}, {scanResultModel.Coll, vulnFilter}} {
			latest, err := storedAssetPage[timestamp](ctx, source.coll, source.filter, bson.M{"_id": 0, "scan_time": 1}, 0, 1, 1)
			if err != nil {
				return nil, err
			}
			if len(latest) > 0 && latest[0].At.After(summary.LastScanTime) {
				summary.LastScanTime = latest[0].At
			}
		}

		summaries[assetId] = summary
	}

	return &GetScanResultSummaryResp{
		Summaries: summaries,
	}, nil
}

// SaveScanResultsReq represents a request to save scan results with history preservation
type SaveScanResultsReq struct {
	TargetId      string
	TaskId        string
	Authority     string
	Host          string
	Port          int
	DirResults    []model.DirScanResult
	VulnResults   []model.ScanResult
	ScanTimestamp time.Time
}

// SaveScanResultsWithHistory saves new scan results and preserves historical data.
// Rescan flow (write-before-delete to avoid data loss on partial failure):
//   - Validate required parameters.
//   - Archive existing results for historical comparison.
//   - Insert new directory and vulnerability results.
//   - Delete only records older than the new scan timestamp (preserves the just-written batch).
//   - Update asset metadata with a merge logic that records only actual changes.
//
// These steps are NOT wrapped in a MongoDB transaction; the write-before-delete ordering
// is the safety mechanism so a mid-flow failure leaves the prior results intact.
const (
	defaultDirPageSize  = 100
	defaultVulnPageSize = 50
)

func (s *ScanResultService) SaveScanResultsWithHistory(ctx context.Context, req *SaveScanResultsReq) error {
	// Validate required parameters
	if req.Host == "" {
		return model.ErrValidationFailed.WithDetails("host is required")
	}
	if req.Port == 0 {
		return model.ErrValidationFailed.WithDetails("port is required")
	}

	// Set default scan timestamp if not provided
	if req.ScanTimestamp.IsZero() {
		req.ScanTimestamp = time.Now()
	}

	// Step 1: Check if target has existing results
	dirScanModel := model.NewDirScanResultModel(s.db)
	scanResultModel := model.NewScanResultModel(s.db)

	// Build filter for existing results
	dirFilter := bson.M{
		"host": req.Host,
		"port": req.Port,
	}
	if req.Authority != "" {
		dirFilter["authority"] = req.Authority
	}

	vulnFilter := bson.M{
		"host": req.Host,
		"port": req.Port,
	}
	if req.Authority != "" {
		vulnFilter["authority"] = req.Authority
	}

	// Check if existing results exist
	existingDirCount, err := dirScanModel.CountByFilter(ctx, dirFilter)
	if err != nil {
		return err
	}

	existingVulnCount, err := scanResultModel.Count(ctx, vulnFilter)
	if err != nil {
		return err
	}

	hasExistingResults := existingDirCount > 0 || existingVulnCount > 0

	// Step 2: If existing results exist, archive them (for historical comparison)
	if hasExistingResults {
		historyService := NewHistoryService(s.db)
		archiveReq := &ArchiveResultsReq{
			TargetId:    req.TargetId,
			Authority:   req.Authority,
			Host:        req.Host,
			Port:        req.Port,
			ArchiveTime: req.ScanTimestamp,
		}

		if err := historyService.ArchiveCurrentResults(ctx, archiveReq); err != nil {
			return fmt.Errorf("archive current scan results: %w", err)
		}
	}

	// Step 3: Save new scan results first, then delete old ones
	// Order matters: write new results BEFORE deleting old ones to avoid data loss
	// if the write fails mid-way (old results are preserved as fallback).
	for i := range req.DirResults {
		req.DirResults[i].ScanTime = req.ScanTimestamp
		req.DirResults[i].Version = 1
		// Use Upsert to avoid duplicates (based on URL)
		if err := dirScanModel.Upsert(ctx, &req.DirResults[i]); err != nil {
			return err
		}
	}

	for i := range req.VulnResults {
		req.VulnResults[i].ScanTime = req.ScanTimestamp
		req.VulnResults[i].Version = 1
		if err := scanResultModel.Insert(ctx, &req.VulnResults[i]); err != nil {
			return fmt.Errorf("save vulnerability scan result: %w", err)
		}
	}

	// Step 4: Remove only records from previous scans after all writes succeed.
	if hasExistingResults {
		oldDirFilter := cloneBSONFilter(dirFilter)
		oldDirFilter["scan_time"] = bson.M{"$lt": req.ScanTimestamp}
		if _, err := dirScanModel.DeleteByFilter(ctx, oldDirFilter); err != nil {
			return fmt.Errorf("delete archived directory scan results: %w", err)
		}

		oldVulnFilter := cloneBSONFilter(vulnFilter)
		oldVulnFilter["scan_time"] = bson.M{"$lt": req.ScanTimestamp}
		if _, err := scanResultModel.DeleteMany(ctx, oldVulnFilter); err != nil {
			return fmt.Errorf("delete archived vulnerability scan results: %w", err)
		}
	}

	// Step 4: Update asset with merge logic and record changes
	assetModel := model.NewAssetModel(s.db)
	assetHistoryModel := model.NewAssetHistoryModel(s.db)

	// Try to find existing asset
	var existingAsset *model.Asset
	if req.Authority != "" {
		existingAsset, _ = assetModel.FindByAuthorityOnly(ctx, req.Authority)
	}
	if existingAsset == nil {
		existingAsset, _ = assetModel.FindByHostPort(ctx, req.Host, req.Port)
	}

	// If asset exists, compare and record changes, then update
	if existingAsset != nil {
		// Calculate changes between old and new scan results
		changes := calculateAssetChanges(existingAsset, req)

		// If there are changes, record them in asset history
		if len(changes) > 0 {
			historyRecord := &model.AssetHistory{
				AssetId:    existingAsset.Id.Hex(),
				Authority:  existingAsset.Authority,
				Host:       existingAsset.Host,
				Port:       existingAsset.Port,
				Service:    existingAsset.Service,
				Title:      existingAsset.Title,
				App:        existingAsset.App,
				HttpStatus: existingAsset.HttpStatus,
				HttpHeader: existingAsset.HttpHeader,
				HttpBody:   existingAsset.HttpBody,
				Banner:     existingAsset.Banner,
				IconHash:   existingAsset.IconHash,
				Screenshot: existingAsset.Screenshot,
				TaskId:     req.TaskId,
				Changes:    changes,
			}

			// History is best-effort. Driver errors may include the rejected
			// document, so report the failure without logging its contents.
			if err := assetHistoryModel.Insert(ctx, historyRecord); err != nil {
				logx.Errorf("Asset history write failed (%T)", err)
			}
		}

		update := bson.M{
			"last_scan_time": req.ScanTimestamp,
			"update_time":    req.ScanTimestamp,
		}

		// 如果检测到变更，标记资产为已更新
		if len(changes) > 0 {
			update["update"] = true
			update["last_status_change_time"] = req.ScanTimestamp
		}

		// Only update fields that are provided in the new scan
		// Preserve user-modified fields like labels, memo, color_tag, etc.
		if err := assetModel.Update(ctx, existingAsset.Id.Hex(), update); err != nil {
			return err
		}
	}

	return nil
}

// calculateAssetChanges compares old asset with new scan results and returns changes
func calculateAssetChanges(oldAsset *model.Asset, newReq *SaveScanResultsReq) []model.FieldChange {
	var changes []model.FieldChange

	// Compare directory scan results count
	oldDirCount := 0 // We don't have old count here, but we can track new additions
	newDirCount := len(newReq.DirResults)
	if newDirCount > 0 {
		changes = append(changes, model.FieldChange{
			Field:    "dirScanResults",
			OldValue: fmt.Sprintf("%d results", oldDirCount),
			NewValue: fmt.Sprintf("%d new results", newDirCount),
		})
	}

	// Compare vulnerability scan results count
	oldVulnCount := 0
	newVulnCount := len(newReq.VulnResults)
	if newVulnCount > 0 {
		changes = append(changes, model.FieldChange{
			Field:    "vulnScanResults",
			OldValue: fmt.Sprintf("%d vulnerabilities", oldVulnCount),
			NewValue: fmt.Sprintf("%d new vulnerabilities", newVulnCount),
		})
	}

	return changes
}

// ==================== Legacy Data Normalization ====================

// normalizeDirScanResult applies default values for legacy directory scan results
// This ensures backward compatibility with existing data that may not have new fields
func normalizeDirScanResult(result *model.DirScanResult) {
	// Requirement 5.1: Assign version 1 to records without version field
	if result.Version == 0 {
		result.Version = 1
	}

	// Requirement 5.6: Handle missing optional fields with appropriate defaults
	// Title defaults to empty string if missing (already handled by Go zero value)
	// But we explicitly ensure it's not nil-like
	if result.Title == "" {
		result.Title = ""
	}

	// Requirement 5.1: If scan_time is missing, use create_time as fallback
	// This treats legacy records as version 1 with their creation time
	if result.ScanTime.IsZero() && !result.CreateTime.IsZero() {
		result.ScanTime = result.CreateTime
	}
}

// normalizeVulnScanResult applies default values for legacy vulnerability scan results
// This ensures backward compatibility with existing data that may not have new fields
func normalizeVulnScanResult(result *model.ScanResult) {
	// Requirement 5.1: Assign version 1 to records without version field
	if result.Version == 0 {
		result.Version = 1
	}

	// Requirement 5.6: Handle missing optional fields with appropriate defaults
	// Process findings to ensure descriptions have appropriate defaults
	for i := range result.Findings {
		// Description can be empty string or remain as is
		// Go's zero value for string is already empty string
		if result.Findings[i].Description == "" {
			result.Findings[i].Description = ""
		}
	}

	// Requirement 5.1: If scan_time is missing, use completed or created time as fallback
	// This treats legacy records as version 1 with their completion/creation time
	if result.ScanTime.IsZero() {
		if !result.Completed.IsZero() {
			result.ScanTime = result.Completed
		} else if !result.Created.IsZero() {
			result.ScanTime = result.Created
		}
	}
}
