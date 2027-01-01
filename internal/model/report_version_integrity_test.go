package model

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func reportDigestFixture() ReportVersion {
	return ReportVersion{
		ID: primitive.NewObjectID(), Owner: "fixture-owner", Kind: "task",
		TaskID: primitive.NewObjectID().Hex(), Source: "current", GeneratedAt: "2026-12-24 12:00:00",
		Status: "SUCCESS", AssetCount: 1,
	}
}

func TestReportVersionDigestMetadata(t *testing.T) {
	meta := reportDigestFixture()
	legacy, err := bson.Marshal(meta)
	require.NoError(t, err)
	require.Zero(t, bson.Raw(legacy).Lookup("content_sha256").Type)
	got, err := reportFileMetadata(legacy, meta.Owner, meta.ID)
	require.NoError(t, err)
	require.Empty(t, got.ContentSHA256)

	meta.ContentSHA256 = strings.Repeat("ab", sha256.Size)
	current, err := bson.Marshal(meta)
	require.NoError(t, err)
	got, err = reportFileMetadata(current, meta.Owner, meta.ID)
	require.NoError(t, err)
	require.Equal(t, meta, got)
	public, err := json.Marshal(got)
	require.NoError(t, err)
	require.NotContains(t, string(public), meta.ContentSHA256)

	var fields bson.D
	require.NoError(t, bson.Unmarshal(legacy, &fields))
	for _, invalid := range []any{
		nil, "", " ", int32(0), strings.Repeat("1", 63), strings.Repeat("f", 65),
		strings.ToUpper(meta.ContentSHA256), strings.Repeat("x", 64),
		bson.A{meta.ContentSHA256}, []byte(meta.ContentSHA256),
	} {
		raw, err := bson.Marshal(append(fields, bson.E{Key: "content_sha256", Value: invalid}))
		require.NoError(t, err)
		_, err = reportFileMetadata(raw, meta.Owner, meta.ID)
		require.ErrorIs(t, err, ErrReportVersionMismatch, "digest: %#v", invalid)
	}
}

const originalReportJSON = `{"rows":["record-A"],"retained":true}` + "\n"

type digestReportRows struct {
	Rows []string `json:"rows"`
}

func compressedReportFixture(t *testing.T, value string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	_, err := io.WriteString(z, value)
	require.NoError(t, err)
	require.NoError(t, z.Close())
	return buf.Bytes()
}

func TestReportVersionDigestGridFS(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("exact published bytes survive a narrower decoder", func(mt *mtest.T) {
		ctx := mt.Context()
		meta := reportDigestFixture()
		meta.ContentSHA256 = "do-not-trust-supplied-digest"
		store := NewReportVersionModel(mt.DB, meta.Owner)
		cursor := func(collection string, row bson.D) bson.D {
			return mtest.CreateCursorResponse(0, "test."+reportBucket+"."+collection, mtest.FirstBatch, row)
		}
		mt.AddMockResponses(cursor("files", bson.D{{Key: "_id", Value: primitive.NewObjectID()}}),
			mtest.CreateSuccessResponse(), mtest.CreateSuccessResponse(), mtest.CreateSuccessResponse())
		require.NoError(mt, store.Insert(ctx, meta, json.RawMessage(originalReportJSON)))
		var stored ReportVersion
		var payload []byte
		for _, event := range mt.GetAllStartedEvents() {
			if event.CommandName != "insert" {
				continue
			}
			doc := event.Command.Lookup("documents", "0").Document()
			switch event.Command.Lookup("insert").StringValue() {
			case reportBucket + ".files":
				require.NoError(mt, bson.Unmarshal(doc.Lookup("metadata").Document(), &stored))
			case reportBucket + ".chunks":
				_, payload = doc.Lookup("data").Binary()
			}
		}
		z, err := gzip.NewReader(bytes.NewReader(payload))
		require.NoError(mt, err)
		raw, err := io.ReadAll(z)
		require.NoError(mt, err)
		require.NoError(mt, z.Close())
		require.Equal(mt, originalReportJSON, string(raw))
		sum := sha256.Sum256(raw)
		require.Equal(mt, hex.EncodeToString(sum[:]), stored.ContentSHA256)
		mt.ClearMockResponses()
		mt.ClearEvents()
		queue := func(version ReportVersion, data []byte) {
			file := cursor("files", bson.D{
				{Key: "_id", Value: version.ID}, {Key: "metadata", Value: version},
				{Key: "length", Value: int64(len(data))}, {Key: "chunkSize", Value: int32(255 * 1024)},
			})
			chunk := cursor("chunks", bson.D{
				{Key: "files_id", Value: version.ID}, {Key: "n", Value: int32(0)}, {Key: "data", Value: data},
			})
			mt.AddMockResponses(file, file, chunk)
		}
		queue(stored, payload)
		var result digestReportRows
		got, err := store.ReadWithMetadata(ctx, meta.Kind, "", meta.ID, &result)
		require.NoError(mt, err)
		require.Equal(mt, stored, got)
		require.Equal(mt, []string{"record-A"}, result.Rows)

		for _, replacement := range []string{
			strings.Replace(originalReportJSON, "record-A", "record-B", 1),
			strings.Replace(originalReportJSON, "true", "false", 1),
			strings.TrimSuffix(originalReportJSON, "\n") + " ",
		} {
			// All alternatives are valid gzip and JSON with one row. The second
			// and third would be invisible if the decoded struct were re-encoded.
			queue(stored, compressedReportFixture(mt.T, replacement))
			dst := digestReportRows{Rows: []string{"unchanged"}}
			_, err := store.ReadWithMetadata(ctx, meta.Kind, "", meta.ID, &dst)
			require.ErrorIs(mt, err, ErrReportVersionMismatch)
			require.Equal(mt, []string{"unchanged"}, dst.Rows)
		}
		wrong := stored
		wrong.ContentSHA256 = strings.Repeat("0", 64)
		queue(wrong, payload)
		_, err = store.Read(ctx, meta.Kind, meta.TaskID, meta.ID, &result)
		require.ErrorIs(mt, err, ErrReportVersionMismatch)

		legacy := stored
		legacy.ContentSHA256 = ""
		queue(legacy, payload)
		var old digestReportRows
		got, err = store.ReadWithMetadata(ctx, meta.Kind, "", meta.ID, &old)
		require.NoError(mt, err)
		require.Empty(mt, got.ContentSHA256)
		require.Equal(mt, []string{"record-A"}, old.Rows)
		for _, event := range mt.GetAllStartedEvents() {
			require.Equal(mt, "find", event.CommandName)
		}
	})
}

// Explicit opt-in only. Every document in this random loopback database is synthetic.
func TestReportVersionDigestMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://"+net.JoinHostPort("127.0.0.1", port)).SetDirect(true))
	require.NoError(t, err)
	db := client.Database("cscan_test_report_digest_" + primitive.NewObjectID().Hex())
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		if err := db.Drop(cleanup); err != nil {
			t.Errorf("drop disposable database: %v", err)
		}
		if err := client.Disconnect(cleanup); err != nil {
			t.Errorf("disconnect disposable client: %v", err)
		}
	}()
	meta := reportDigestFixture()
	store := NewReportVersionModel(db, meta.Owner)
	require.NoError(t, store.Insert(ctx, meta, json.RawMessage(originalReportJSON)))
	var result digestReportRows
	got, err := store.ReadWithMetadata(ctx, meta.Kind, "", meta.ID, &result)
	require.NoError(t, err)
	require.Equal(t, []string{"record-A"}, result.Rows)
	sum := sha256.Sum256([]byte(originalReportJSON))
	require.Equal(t, hex.EncodeToString(sum[:]), got.ContentSHA256)

	// Preserve the original summary and a valid GridFS stream, replacing just one row.
	replacement := compressedReportFixture(t, strings.Replace(originalReportJSON, "record-A", "record-B", 1))
	chunks := db.Collection(reportBucket + ".chunks")
	changed, err := chunks.UpdateOne(ctx, bson.M{"files_id": meta.ID, "n": 0}, bson.M{"$set": bson.M{"data": replacement}})
	require.NoError(t, err)
	require.EqualValues(t, 1, changed.ModifiedCount)
	_, err = store.files().UpdateByID(ctx, meta.ID, bson.M{"$set": bson.M{"length": int64(len(replacement))}})
	require.NoError(t, err)
	var rejected digestReportRows
	_, err = store.ReadWithMetadata(ctx, meta.Kind, "", meta.ID, &rejected)
	require.ErrorIs(t, err, ErrReportVersionMismatch)
	require.Empty(t, rejected.Rows)

	// Build a separate fixture with the legacy absent field. Neither reading nor
	// listing should attach a new digest to an existing snapshot.
	legacy := reportDigestFixture()
	require.NoError(t, store.Insert(ctx, legacy, json.RawMessage(originalReportJSON)))
	changed, err = store.files().UpdateByID(ctx, legacy.ID, bson.M{"$unset": bson.M{"metadata.content_sha256": 1}})
	require.NoError(t, err)
	require.EqualValues(t, 1, changed.ModifiedCount)
	var old digestReportRows
	got, err = store.ReadWithMetadata(ctx, legacy.Kind, "", legacy.ID, &old)
	require.NoError(t, err)
	require.Empty(t, got.ContentSHA256)
	require.Equal(t, []string{"record-A"}, old.Rows)
	for _, invalid := range []any{"", nil, strings.Repeat("z", 64)} {
		_, err = store.files().UpdateByID(ctx, meta.ID, bson.M{"$set": bson.M{"metadata.content_sha256": invalid}})
		require.NoError(t, err)
		_, err = store.ReadWithMetadata(ctx, meta.Kind, "", meta.ID, &rejected)
		require.ErrorIs(t, err, ErrReportVersionMismatch)
		rows, total, err := store.History(ctx, "", "", 1, 10)
		require.NoError(t, err)
		require.EqualValues(t, 2, total)
		require.ElementsMatch(t, []ReportVersion{legacy, {Invalid: true}}, rows)
	}
	raw, err := store.files().FindOne(ctx, bson.M{"_id": legacy.ID}).Raw()
	require.NoError(t, err)
	require.Zero(t, raw.Lookup("metadata", "content_sha256").Type)
}
