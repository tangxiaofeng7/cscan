package model

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/gridfs"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// ReportVersion holds only the history row. Screenshots and other details are
// part of the immutable GridFS content, never part of a list query.
type ReportVersion struct {
	Invalid       bool               `bson:"-" json:"invalid,omitempty"`
	ID            primitive.ObjectID `bson:"version_id" json:"versionId"`
	Owner         string             `bson:"owner" json:"-"`
	AutoRevision  string             `bson:"auto_revision,omitempty" json:"-"`
	ContentSHA256 string             `bson:"content_sha256,omitempty" json:"-"`
	Kind          string             `bson:"kind" json:"kind"`
	GeneratedAt   string             `bson:"generated_at" json:"generatedAt"`
	Source        string             `bson:"source" json:"source"`
	TaskID        string             `bson:"task_id,omitempty" json:"taskId,omitempty"`
	TaskName      string             `bson:"task_name,omitempty" json:"taskName,omitempty"`
	Status        string             `bson:"status,omitempty" json:"status,omitempty"`
	AssetCount    int                `bson:"asset_count" json:"assetCount"`
	VulCount      int                `bson:"vul_count" json:"vulCount"`
	DirScanCount  int                `bson:"dir_scan_count" json:"dirScanCount"`
	Period        string             `bson:"period,omitempty" json:"period,omitempty"`
	Start         string             `bson:"start,omitempty" json:"start,omitempty"`
	End           string             `bson:"end,omitempty" json:"end,omitempty"`
}

// A malformed row still occupies its original page slot. Never serialize its ID,
// owner, title, counts or any other values that might belong to a different report.
func (v ReportVersion) MarshalJSON() ([]byte, error) {
	if v.Invalid {
		return []byte(`{"invalid":true}`), nil
	}
	type publicVersion ReportVersion
	return json.Marshal(publicVersion(v))
}

var (
	ErrReportVersionMismatch = errors.New("inconsistent report version")
	ErrReportOwnerMismatch   = errors.New("inconsistent report owner")
	errInvalidReportPayload  = errors.New("invalid report payload")
)

// ValidHistoryMetadata checks the fields produced by the task and periodic
// publishers. No content download is needed to check a history page.
func (v ReportVersion) ValidHistoryMetadata() bool {
	if v.Invalid || v.ID.IsZero() || strings.TrimSpace(v.GeneratedAt) == "" {
		return false
	}
	switch v.Kind {
	case "task":
		id, err := primitive.ObjectIDFromHex(v.TaskID)
		return err == nil && !id.IsZero() && (v.Source == "current" || v.Source == "execution") &&
			v.Period == "" && v.Start == "" && v.End == "" &&
			v.AssetCount >= 0 && v.VulCount >= 0 && v.DirScanCount >= 0
	case "periodic":
		start, e1 := time.Parse(time.DateOnly, v.Start)
		end, e2 := time.Parse(time.DateOnly, v.End)
		return v.TaskID == "" && v.TaskName == "" && v.Status == "" && v.Source == "current" &&
			(v.Period == "daily" || v.Period == "weekly" || v.Period == "monthly") &&
			e1 == nil && e2 == nil && !end.Before(start)
	default:
		return false
	}
}

const reportBucket = "report_versions"

// Only automatic task versions carry this key. Legacy and explicitly requested
// versions can coexist with them and with one another.
const autoRevisionIndex = "report_auto_revision"

type ExistingReportRevision struct{ ID primitive.ObjectID }

func (ExistingReportRevision) Error() string { return "automatic report version already exists" }

// GridFS publishes its files document only when the upload completes. History
// and export both consult that document. There is no update or replace path.
type ReportVersionModel struct {
	db    *mongo.Database
	owner string
}

func NewReportVersionModel(db *mongo.Database, owner string) *ReportVersionModel {
	return &ReportVersionModel{db: db, owner: owner}
}

func (m *ReportVersionModel) files() *mongo.Collection {
	return m.db.Collection(reportBucket + ".files")
}

func reportDeadline(ctx context.Context) time.Time {
	if t, ok := ctx.Deadline(); ok {
		return t
	}
	return time.Now().Add(30 * time.Second)
}

func reportStorage(ctx context.Context, db *mongo.Database, name string) (*gridfs.Bucket, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bucket, err := gridfs.NewBucket(db, options.GridFSBucket().SetName(name))
	if err != nil {
		return nil, err
	}
	// The v1 GridFS streams take deadlines instead of a context.
	deadline := reportDeadline(ctx)
	_ = bucket.SetWriteDeadline(deadline)
	_ = bucket.SetReadDeadline(deadline)
	return bucket, nil
}

func writeReportPayload(ctx context.Context, db *mongo.Database, name string, id any, filename string, meta, data any) error {
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	if name == reportBucket {
		version, ok := meta.(ReportVersion)
		if !ok {
			return ErrReportVersionMismatch
		}
		// Bind a personal version to the exact JSON bytes published with it.
		// This cannot establish the provenance of records before publication.
		digest := sha256.New()
		if err := json.NewEncoder(io.MultiWriter(z, digest)).Encode(data); err != nil {
			return err
		}
		version.ContentSHA256 = hex.EncodeToString(digest.Sum(nil))
		meta = version
	} else if err := json.NewEncoder(z).Encode(data); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	bucket, err := reportStorage(ctx, db, name)
	if err != nil {
		return err
	}
	return bucket.UploadFromStreamWithID(id, filename+".json.gz", &buf, options.GridFSUpload().SetMetadata(meta))
}

func (m *ReportVersionModel) Insert(ctx context.Context, meta ReportVersion, data any) error {
	if m.owner == "" || meta.ID.IsZero() {
		return errors.New("missing report owner or ID")
	}
	meta.Owner = m.owner
	if meta.AutoRevision != "" {
		if meta.Kind != "task" || meta.TaskID == "" {
			return ErrReportVersionMismatch
		}
		// Provision before publishing. The optional history indexes below do
		// not wait for concurrent creation and cannot enforce this invariant.
		_, err := m.files().Indexes().CreateOne(ctx, mongo.IndexModel{
			Keys: bson.D{{Key: "metadata.owner", Value: 1}, {Key: "metadata.task_id", Value: 1}, {Key: "metadata.auto_revision", Value: 1}},
			Options: options.Index().SetName(autoRevisionIndex).SetUnique(true).
				SetPartialFilterExpression(bson.M{"metadata.auto_revision": bson.M{"$exists": true}}),
		})
		if err != nil {
			return err
		}
	}
	if err := writeReportPayload(ctx, m.db, reportBucket, meta.ID, meta.ID.Hex(), meta, data); err != nil {
		if meta.AutoRevision != "" && mongo.IsDuplicateKeyError(err) && strings.Contains(err.Error(), "index: "+autoRevisionIndex+" ") {
			// GridFS wrote the losing upload's chunks before the unique index
			// rejected its files document. Never clean up on an ambiguous error.
			if _, err := m.db.Collection(reportBucket+".chunks").DeleteMany(ctx, bson.M{"files_id": meta.ID}); err != nil {
				return err
			}
			filter := m.filter(meta.Kind, meta.TaskID)
			filter["metadata.auto_revision"] = meta.AutoRevision
			raw, err := m.files().FindOne(ctx, filter).Raw()
			if err != nil {
				return err
			}
			previous, err := m.identify(raw, meta.Kind, meta.TaskID, primitive.NilObjectID)
			if err != nil || previous.AutoRevision != meta.AutoRevision {
				return ErrReportVersionMismatch
			}
			return ExistingReportRevision{ID: previous.ID}
		}
		return err
	}
	// Index creation is confined to the write path. Failure to provision an
	// optional index must not make a committed version look like a failed save.
	_ = ensureIndexes(m.files(), []mongo.IndexModel{
		{Keys: bson.D{{Key: "metadata.owner", Value: 1}, {Key: "uploadDate", Value: -1}, {Key: "_id", Value: -1}}},
		{Keys: bson.D{{Key: "metadata.owner", Value: 1}, {Key: "metadata.kind", Value: 1}, {Key: "metadata.task_id", Value: 1}, {Key: "uploadDate", Value: -1}, {Key: "_id", Value: -1}}},
	})
	return nil
}

func (m *ReportVersionModel) filter(kind, taskID string) bson.M {
	// Equality alone also matches array elements. Only a scalar account ID is an owner.
	filter := bson.M{"metadata.owner": m.owner,
		"$expr": bson.M{"$eq": bson.A{bson.M{"$type": "$metadata.owner"}, "string"}}}
	if kind != "" {
		filter["metadata.kind"] = kind
	}
	if taskID != "" {
		filter["metadata.task_id"] = taskID
	}
	return filter
}

var latestReportFirst = bson.D{{Key: "uploadDate", Value: -1}, {Key: "_id", Value: -1}}

func reportFileMetadata(doc bson.Raw, owner string, id primitive.ObjectID) (ReportVersion, error) {
	actualOwner, ok := doc.Lookup("owner").StringValueOK()
	if !ok || actualOwner != owner {
		return ReportVersion{}, ErrReportOwnerMismatch
	}
	versionID, ok := doc.Lookup("version_id").ObjectIDOK()
	var v ReportVersion
	if !ok || versionID != id || bson.Unmarshal(doc, &v) != nil || v.ID != id || v.Owner != owner {
		return ReportVersion{}, ErrReportVersionMismatch
	}
	// Only absence identifies a legacy row. A null, empty or malformed digest
	// must never silently disable verification of a published version.
	if field := doc.Lookup("content_sha256"); field.Type != 0 {
		value, ok := field.StringValueOK()
		if !ok || value != v.ContentSHA256 || len(value) != 2*sha256.Size || value != strings.ToLower(value) {
			return ReportVersion{}, ErrReportVersionMismatch
		}
		if _, err := hex.DecodeString(value); err != nil {
			return ReportVersion{}, ErrReportVersionMismatch
		}
	}
	return v, nil
}

func (m *ReportVersionModel) identify(raw bson.Raw, kind, taskID string, requested primitive.ObjectID) (ReportVersion, error) {
	id, hasID := raw.Lookup("_id").ObjectIDOK()
	doc, hasMeta := raw.Lookup("metadata").DocumentOK()
	if !hasID || id.IsZero() || (!requested.IsZero() && id != requested) || !hasMeta {
		return ReportVersion{}, ErrReportVersionMismatch
	}
	v, err := reportFileMetadata(doc, m.owner, id)
	if err != nil {
		return ReportVersion{}, err
	}
	if (kind != "" && v.Kind != kind) || (taskID != "" && v.TaskID != taskID) {
		return ReportVersion{}, ErrReportVersionMismatch
	}
	return v, nil
}

func (m *ReportVersionModel) History(ctx context.Context, kind, taskID string, page, size int) ([]ReportVersion, int64, error) {
	if strings.TrimSpace(m.owner) == "" || page < 1 || size < 1 || size > 100 {
		return nil, 0, errors.New("invalid report history request")
	}
	filter := m.filter(kind, taskID)
	total, err := m.files().CountDocuments(ctx, filter)
	if err != nil {
		return nil, 0, err
	}
	items := []ReportVersion{}
	if int64(page-1) > total/int64(size) || total == 0 {
		return items, total, nil
	}
	opts := options.Find().SetProjection(bson.M{"_id": 1, "metadata": 1}).SetSort(latestReportFirst).
		SetSkip(int64(page-1) * int64(size)).SetLimit(int64(size))
	cur, err := m.files().Find(ctx, filter, opts)
	if err != nil {
		return nil, 0, err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		row, err := m.identify(cur.Current, kind, taskID, primitive.NilObjectID)
		if err != nil || !row.ValidHistoryMetadata() {
			row = ReportVersion{Invalid: true}
		}
		items = append(items, row)
	}
	return items, total, cur.Err()
}

// Read returns mongo.ErrNoDocuments only if the scoped metadata query missed.
// A damaged or missing payload must never trigger a live regeneration.
func (m *ReportVersionModel) Read(ctx context.Context, kind, taskID string, id primitive.ObjectID, dst any) (primitive.ObjectID, error) {
	meta, err := m.selectVersion(ctx, kind, taskID, id)
	if err != nil {
		return primitive.NilObjectID, err
	}
	return meta.ID, readReportFile(ctx, m.db, reportBucket, meta.ID, dst, &meta)
}

// ReadWithMetadata lets the report reader compare the selected history row to
// the decoded body, including when only a version ID was supplied.
func (m *ReportVersionModel) ReadWithMetadata(ctx context.Context, kind, taskID string, id primitive.ObjectID, dst any) (ReportVersion, error) {
	meta, err := m.selectVersion(ctx, kind, taskID, id)
	if err != nil {
		return ReportVersion{}, err
	}
	if !meta.ValidHistoryMetadata() {
		return ReportVersion{}, ErrReportVersionMismatch
	}
	err = readReportFile(ctx, m.db, reportBucket, meta.ID, dst, &meta)
	if err != nil && damagedReportContent(err) {
		return ReportVersion{}, ErrReportVersionMismatch
	}
	return meta, err
}

// A published version with missing chunks or invalid content is inconsistent.
// Keep transport, deadline and database errors distinct from content errors.
func damagedReportContent(err error) bool {
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	var compressed flate.CorruptInputError
	return errors.As(err, &syntax) || errors.As(err, &shape) || errors.As(err, &compressed) ||
		errors.Is(err, errInvalidReportPayload) || errors.Is(err, gzip.ErrHeader) || errors.Is(err, gzip.ErrChecksum) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		errors.Is(err, gridfs.ErrFileNotFound) || errors.Is(err, gridfs.ErrMissingChunkSize) ||
		errors.Is(err, gridfs.ErrWrongIndex) || errors.Is(err, gridfs.ErrWrongSize)
}

// TaskVersionMetadata reads only the caller's exact task version. It never
// opens a GridFS payload or falls back to the latest version.
func (m *ReportVersionModel) TaskVersionMetadata(ctx context.Context, task, id primitive.ObjectID) (ReportVersion, error) {
	if task.IsZero() || id.IsZero() {
		return ReportVersion{}, ErrReportVersionMismatch
	}
	v, err := m.selectVersion(ctx, "task", task.Hex(), id)
	if err != nil {
		return ReportVersion{}, err
	}
	if !v.ValidHistoryMetadata() {
		return ReportVersion{}, ErrReportVersionMismatch
	}
	return v, nil
}

func (m *ReportVersionModel) selectVersion(ctx context.Context, kind, taskID string, id primitive.ObjectID) (ReportVersion, error) {
	if strings.TrimSpace(m.owner) == "" || kind == "" || (id.IsZero() && taskID == "") {
		return ReportVersion{}, errors.New("missing report selector")
	}
	filter := m.filter(kind, taskID)
	if !id.IsZero() {
		filter["_id"] = id
	}
	opts := options.FindOne().SetProjection(bson.M{"_id": 1, "metadata": 1}).SetSort(latestReportFirst)
	raw, err := m.files().FindOne(ctx, filter, opts).Raw()
	if err != nil {
		return ReportVersion{}, err
	}
	return m.identify(raw, kind, taskID, id)
}

func readReportPayload(ctx context.Context, db *mongo.Database, name string, id, dst any) error {
	return readReportFile(ctx, db, name, id, dst, nil)
}

func readReportFile(ctx context.Context, db *mongo.Database, name string, id, dst any, expected *ReportVersion) error {
	bucket, err := reportStorage(ctx, db, name)
	if err != nil {
		return err
	}
	stream, err := bucket.OpenDownloadStream(id)
	if err != nil {
		return err
	}
	defer stream.Close()
	if expected != nil {
		file := stream.GetFile()
		if file == nil || file.ID != expected.ID {
			return ErrReportVersionMismatch
		}
		meta, err := reportFileMetadata(file.Metadata, expected.Owner, expected.ID)
		if err != nil {
			return err
		}
		if meta != *expected {
			return ErrReportVersionMismatch
		}
	}
	if err := stream.SetReadDeadline(reportDeadline(ctx)); err != nil {
		return err
	}
	z, err := gzip.NewReader(stream)
	if err != nil {
		return err
	}
	defer z.Close()
	if expected == nil || expected.ContentSHA256 == "" {
		return decodeReportJSON(z, dst, expected != nil)
	}
	// Stage the decoded value until the entire stream is verified. This avoids
	// exposing a replaced row on error or buffering a second copy of a large report.
	target := reflect.ValueOf(dst)
	if target.Kind() != reflect.Pointer || target.IsNil() {
		return &json.InvalidUnmarshalError{Type: reflect.TypeOf(dst)}
	}
	staged := reflect.New(target.Elem().Type())
	digest := sha256.New()
	if err := decodeReportJSON(io.TeeReader(z, digest), staged.Interface(), true); err != nil {
		return err
	}
	if hex.EncodeToString(digest.Sum(nil)) != expected.ContentSHA256 {
		return ErrReportVersionMismatch
	}
	target.Elem().Set(staged.Elem())
	return nil
}

func decodeReportJSON(src io.Reader, dst any, personal bool) error {
	dec := json.NewDecoder(src)
	if err := dec.Decode(dst); err != nil {
		return err
	}
	// Consume through EOF so a truncated gzip trailer cannot pass as a report.
	if err := dec.Decode(new(any)); err != io.EOF {
		if personal && err != nil {
			return err
		}
		return errInvalidReportPayload
	}
	return nil
}
