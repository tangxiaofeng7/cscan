package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredRecordClearReviewMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	const menu = "/asset-management/space-search"
	for _, role := range []*model.Role{
		{Name: model.RoleAdmin, MenuPaths: []string{menu}},
		{Name: "review-limited", MenuPaths: []string{}, IsSuperadmin: true},
		{Name: "review-reader", MenuPaths: []string{menu}},
	} {
		require.NoError(t, a.s.RoleModel.Insert(ctx, role))
	}
	_, admin := a.account(t, "review-admin", model.RoleAdmin)
	_, noMenu := a.account(t, "review-limited", "review-limited")
	_, reader := a.account(t, "review-reader", "review-reader")

	// Distinct totals detect previews accidentally reading another collection.
	cases := []struct {
		path, collection string
		count, events    int
	}{
		{"dirscan/result/clear/review", "dirscan_result", 1, 0},
		{"jsfinder/clear/review", "jsfinder", 2, 0},
		{"vul/clear/review", "vul", 3, 1},
	}
	const marker = "private-preview-fixture"
	hidden := []string{marker}
	for _, tc := range cases {
		for i := 0; i < tc.count; i++ {
			id := primitive.NewObjectID()
			hidden = append(hidden, id.Hex())
			row := bson.M{"_id": id, "host": marker + ".invalid", "response": marker + "-body"}
			if tc.collection == "vul" && i == 0 {
				row["resolution_events"] = bson.A{bson.M{
					"status": "fixed", "at": time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
					"decision": bson.M{"actor": marker + "-actor", "remark": marker + "-note"},
				}}
			}
			_, err := a.s.MongoDB.Collection(tc.collection).InsertOne(ctx, row)
			require.NoError(t, err)
		}
	}
	snapshot := func(t *testing.T) map[string][]bson.Raw {
		t.Helper()
		records := make(map[string][]bson.Raw)
		for _, name := range []string{"dirscan_result", "jsfinder", "vul", "risk_resolution_history"} {
			cur, err := a.s.MongoDB.Collection(name).Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
			require.NoError(t, err)
			var rows []bson.Raw
			require.NoError(t, cur.All(ctx, &rows))
			records[name] = rows
		}
		return records
	}
	before := snapshot(t)
	for _, tc := range cases {
		t.Run(tc.collection, func(t *testing.T) {
			path := tc.path
			check := func(session, body string, status, code int) {
				t.Helper()
				// RawMessage preserves duplicate fields to exercise the HTTP parser.
				var raw json.RawMessage
				a.check(t, session, http.MethodPost, "/api/v1/"+path, json.RawMessage(body), status, code, &raw)
				for _, value := range hidden {
					require.False(t, bytes.Contains(raw, []byte(value)), "preview exposed stored data")
				}
				var reply struct {
					Count          int
					DeletedCount   *int
					RetainedEvents *int
					PreviewID      string
				}
				require.NoError(t, json.Unmarshal(raw, &reply))
				if status == http.StatusOK {
					require.NotNil(t, reply.DeletedCount)
					require.Zero(t, *reply.DeletedCount)
				}
				if code == 0 {
					require.Equal(t, tc.count, reply.Count)
					require.Equal(t, &tc.events, reply.RetainedEvents)
					require.Regexp(t, "^[a-f0-9]{64}$", reply.PreviewID)
				} else {
					require.Zero(t, reply.Count)
					require.Empty(t, reply.PreviewID)
					require.Nil(t, reply.RetainedEvents)
				}
				require.Equal(t, before, snapshot(t), "preview changed stored records or history")
				t.Logf("POST /api/v1/%s http=%d business=%d", path, status, code)
			}
			const preview = `{"scope":"global","preview":true}`
			check("", preview, 401, 401)
			check(noMenu, preview, 403, 403)
			check(reader, preview, 403, 403)
			check(admin, preview, 200, 0)
			// Only preview and invalid forms. Never authorize removal of any row.
			for _, body := range []string{
				`{}`, `{"scope":"filtered","preview":true}`,
				`{"scope":"global","preview":true,"targetId":"private-preview-fixture"}`,
				`{"scope":"global","preview":true,"confirm":true}`,
				`{"scope":"global","preview":true,"expectedCount":1}`,
				`{"scope":"global","preview":"true"}`,
				`{"scope":"global","preview":false,"preview":true}`,
				`{"scope":"filtered","sco\u0070e":"global","preview":true}`,
				`{"scope":"global","Preview":true}`,
				`{"scope":"global","preview":true,"expectedCount":null}`,
			} {
				check(admin, body, 200, 400)
			}
		})
	}
}
