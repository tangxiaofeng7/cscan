package logic

import (
	"context"
	"errors"
	"time"
	_ "time/tzdata"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

const (
	taskReportKind     = "task"
	periodicReportKind = "periodic"
	contentRecorded    = "recorded"
	contentMatched     = "matched"
	contentLegacy      = "legacy"
)

var reportLocation = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("Asia/Shanghai", 8*3600)
	}
	return loc
}()

func reportTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.In(reportLocation).Format(time.DateTime)
}

type reportError struct {
	Code int
	Msg  string
}

func (e reportError) Error() string { return e.Msg }

func ReportErrorStatus(err error) (int, string) {
	var known reportError
	if errors.As(err, &known) {
		return known.Code, known.Msg
	}
	if errors.Is(err, mongo.ErrNoDocuments) || errors.Is(err, model.ErrReportOwnerMismatch) {
		return 404, "报告版本不存在"
	}
	if errors.Is(err, model.ErrReportVersionMismatch) {
		return 409, "报告版本信息不一致，无法读取"
	}
	logx.Errorf("report operation failed: %T", err)
	return 500, "报告处理失败，请重试"
}

func reportObjectID(value string) (primitive.ObjectID, error) {
	id, err := primitive.ObjectIDFromHex(value)
	if err != nil || id.IsZero() {
		return primitive.NilObjectID, reportError{400, "无效的报告版本或任务 ID"}
	}
	return id, nil
}

func reportStore(ctx context.Context, svcCtx *svc.ServiceContext) *model.ReportVersionModel {
	return model.NewReportVersionModel(svcCtx.MongoDB, middleware.GetUserId(ctx))
}

// Keep execution time and publication time distinct. A saved user version
// built from the ledger cannot acquire execution provenance on a later read.
func saveReport(ctx context.Context, svcCtx *svc.ServiceContext, info *types.ReportVersionInfo, meta model.ReportVersion, payload any) error {
	// This is a result of the current operation, never a claim saved in the body.
	info.ContentCheck = ""
	info.VersionId = ""
	if info.GeneratedAt == "" {
		info.GeneratedAt = reportTime(time.Now())
	}
	if info.Source == "" {
		info.Source = "current"
	}
	if len(info.Unavailable) != 0 || (meta.Kind == taskReportKind && middleware.GetTokenId(ctx) != "") {
		return nil
	}
	if meta.Kind == periodicReportKind {
		data, ok := payload.(*types.ReportPeriodicData)
		if !ok || !validPeriodicData(data) || data.Period != meta.Period || data.Start != meta.Start || data.End != meta.End {
			info.Unavailable = append(info.Unavailable, "consistency")
			return nil
		}
	}
	meta.ID, meta.GeneratedAt, meta.Source = primitive.NewObjectID(), info.GeneratedAt, info.Source
	info.VersionId = meta.ID.Hex()
	if err := reportStore(ctx, svcCtx).Insert(ctx, meta, payload); err != nil {
		info.VersionId = ""
		var existing model.ExistingReportRevision
		if errors.As(err, &existing) {
			return err
		}
		logx.WithContext(ctx).Errorf("report version save failed: %T", err)
		info.Unavailable = append(info.Unavailable, "snapshot")
		return err
	}
	info.ContentCheck = contentRecorded
	return nil
}

func checkReportVersion(meta model.ReportVersion, info *types.ReportVersionInfo) error {
	if !meta.ValidHistoryMetadata() || info.VersionId != meta.ID.Hex() || info.GeneratedAt != meta.GeneratedAt ||
		info.Source != meta.Source || len(info.Unavailable) != 0 {
		return reportError{409, "报告版本不完整，请重新生成"}
	}
	// ReadWithMetadata has checked the digest when present. Always override
	// any contentCheck value supplied by the stored JSON itself.
	info.ContentCheck = contentLegacy
	if meta.ContentSHA256 != "" {
		info.ContentCheck = contentMatched
	}
	return nil
}

func appendReportContentCheck(rows [][]any, check string) [][]any {
	var text string
	switch check {
	case contentRecorded:
		text = "已记录保存时的正文摘要"
	case contentMatched:
		text = "正文与保存时的摘要一致"
	case contentLegacy:
		text = "旧版本缺少正文摘要，无法核对"
	default:
		return rows
	}
	return append(rows, []any{"个人版本正文核对", text})
}

func readTaskVersion(ctx context.Context, svcCtx *svc.ServiceContext, taskID string, versionID primitive.ObjectID) (*types.ReportData, error) {
	var data types.ReportData
	meta, err := reportStore(ctx, svcCtx).ReadWithMetadata(ctx, taskReportKind, taskID, versionID, &data)
	if err != nil {
		return nil, err
	}
	if err := checkReportVersion(meta, &data.ReportVersionInfo); err != nil {
		return nil, err
	}
	if data.TaskId != meta.TaskID || (meta.AutoRevision != "" && meta.AutoRevision != data.Revision) ||
		(meta.TaskName != "" && data.TaskName != meta.TaskName) ||
		(meta.Status != "" && data.Status != meta.Status) ||
		data.AssetCount != meta.AssetCount || data.AssetCount != len(data.Assets) ||
		data.VulCount != meta.VulCount || data.VulCount != len(data.Vuls) ||
		data.DirScanCount != meta.DirScanCount || data.DirScanCount != len(data.DirScans) {
		return nil, reportError{409, "报告内容与任务不一致，请重新生成"}
	}
	if !validReportSource(&data) {
		return nil, reportError{409, "报告来源与留证信息不一致"}
	}
	if !validReportFindings(&data) {
		return nil, reportError{409, "报告结论、统计与明细不一致，无法核实"}
	}
	return &data, nil
}

func readPeriodicVersion(ctx context.Context, svcCtx *svc.ServiceContext, versionID, period, end string) (*types.ReportPeriodicData, error) {
	id, err := reportObjectID(versionID)
	if err != nil {
		return nil, err
	}
	var saved storedPeriod
	meta, err := reportStore(ctx, svcCtx).ReadWithMetadata(ctx, periodicReportKind, "", id, &saved)
	if err != nil {
		return nil, err
	}
	data := types.ReportPeriodicData(saved)
	if err := checkReportVersion(meta, &data.ReportVersionInfo); err != nil {
		return nil, err
	}
	if data.Period != meta.Period || data.Start != meta.Start || data.End != meta.End ||
		(period != "" && period != data.Period) || (end != "" && end != data.End) {
		return nil, reportError{409, "报告版本与周期条件不一致"}
	}
	if !validPeriodicData(&data) {
		return nil, reportError{409, "周期报告统计、明细或时间范围不一致，无法核实"}
	}
	return &data, nil
}

type ReportHistoryResp struct {
	Code  int                   `json:"code"`
	Msg   string                `json:"msg"`
	List  []model.ReportVersion `json:"list"`
	Total int64                 `json:"total"`
}

func ReportHistory(ctx context.Context, svcCtx *svc.ServiceContext, req types.ReportHistoryReq) *ReportHistoryResp {
	if req.Kind != "" && req.Kind != taskReportKind && req.Kind != periodicReportKind {
		return &ReportHistoryResp{Code: 400, Msg: "报告类型无效"}
	}
	if req.TaskId != "" {
		id, err := reportObjectID(req.TaskId)
		if err != nil || req.Kind == periodicReportKind {
			return &ReportHistoryResp{Code: 400, Msg: "任务条件无效"}
		}
		req.Kind, req.TaskId = taskReportKind, id.Hex()
	}
	if req.PageSize <= 0 {
		req.PageSize = 20
	}
	list, total, err := reportStore(ctx, svcCtx).History(ctx, req.Kind, req.TaskId, max(1, req.Page), min(100, req.PageSize))
	if err != nil {
		code, msg := ReportErrorStatus(err)
		return &ReportHistoryResp{Code: code, Msg: msg}
	}
	return &ReportHistoryResp{Msg: "success", List: list, Total: total}
}
