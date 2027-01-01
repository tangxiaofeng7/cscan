package logic

import (
	"context"
	"net"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// Opt in only with a disposable loopback database. All records are synthetic.
func TestMainTaskDraftMetadataPreservationMongo(t *testing.T) {
	port := testdb.Port(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://"+net.JoinHostPort("127.0.0.1", port)).SetDirect(true))
	require.NoError(t, err)
	db := client.Database("cscan_test_draft_metadata_" + primitive.NewObjectID().Hex())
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
	records := db.Collection("maintask")
	editor := NewMainTaskUpdateLogic(ctx, &svc.ServiceContext{MongoDB: db})

	for _, fixture := range []struct {
		name     string
		revision int64
		tags     any
	}{
		{"legacy draft with null tags", 0, nil},
		{"versioned draft with existing tags", 7, bson.A{"原标签"}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			id := primitive.NewObjectID()
			originalTime := time.Date(2024, 2, 29, 12, 0, 0, 0, time.UTC)
			record := bson.D{
				{Key: "_id", Value: id},
				{Key: "task_id", Value: id.Hex()},
				{Key: "name", Value: "原名称"},
				{Key: "status", Value: "CREATED"},
				{Key: "org_id", Value: "group-original"},
				{Key: "archived", Value: false},
				{Key: "tags", Value: fixture.tags},
				{Key: "config", Value: "  opaque-anonymous-placeholder\n"},
				{Key: "create_time", Value: originalTime},
				{Key: "update_time", Value: originalTime},
				{Key: "legacy_null", Value: nil},
				{Key: "legacy_empty", Value: ""},
				{Key: "legacy_unknown", Value: bson.D{
					{Key: "values", Value: bson.A{nil, int32(1), int64(1), false, bson.D{}, bson.A{}}},
					{Key: "bytes", Value: primitive.Binary{Subtype: 0, Data: []byte{0, 1, 2}}},
				}},
			}
			if fixture.revision > 0 {
				record = append(record, bson.E{Key: "draft_revision", Value: fixture.revision})
			}
			_, err := records.InsertOne(ctx, record)
			require.NoError(t, err)
			read := func() bson.Raw {
				t.Helper()
				raw, err := records.FindOne(ctx, bson.M{"_id": id}).Raw()
				require.NoError(t, err)
				return raw
			}
			// Compare every untouched element in raw BSON order, including type bytes,
			// embedded field order, null values and fields absent from the Go model.
			untouched := func(raw bson.Raw, edited string) []bson.RawElement {
				t.Helper()
				elements, err := raw.Elements()
				require.NoError(t, err)
				var result []bson.RawElement
				for _, element := range elements {
					switch element.Key() {
					case edited, "update_time", "draft_revision":
						continue
					}
					result = append(result, element)
				}
				return result
			}
			revision := fixture.revision
			for _, step := range []struct {
				field string
				name  string
				tags  []string
			}{
				{"name", "更名后", nil},
				{"tags", "", []string{"复核", "归类"}},
				{"tags", "", []string{}},
			} {
				before := read()
				req := &types.MainTaskUpdateReq{
					Id: id.Hex(), DraftRevision: &revision, Name: step.name, Tags: step.tags,
				}
				resp, err := editor.MainTaskUpdate(req)
				require.NoError(t, err)
				require.Zero(t, resp.Code, resp.Msg)
				after := read()
				require.Equal(t, untouched(before, step.field), untouched(after, step.field), "changed fields outside %s", step.field)
				require.Equal(t, revision+1, after.Lookup("draft_revision").AsInt64())
				require.Equal(t, bson.TypeDateTime, after.Lookup("update_time").Type)
				require.False(t, after.Lookup("update_time").Time().Before(before.Lookup("update_time").Time()))
				if step.field == "name" {
					require.Equal(t, step.name, after.Lookup("name").StringValue())
				} else {
					var tags []string
					require.NoError(t, after.Lookup("tags").Unmarshal(&tags))
					require.Equal(t, step.tags, tags)
				}

				// A stale edit must leave even the revision and timestamp byte-for-byte untouched.
				stale := &types.MainTaskUpdateReq{Id: id.Hex(), DraftRevision: &revision}
				if step.field == "name" {
					stale.Name = "过期改名"
				} else {
					stale.Tags = []string{"过期标签"}
				}
				resp, err = editor.MainTaskUpdate(stale)
				require.NoError(t, err)
				require.Equal(t, 409, resp.Code, resp.Msg)
				require.Equal(t, after, read())
				revision++
			}
		})
	}
}
