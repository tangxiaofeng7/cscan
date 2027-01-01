package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRegisteredRecordChangesMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	const menu = "/asset-management/space-search"
	for _, role := range []*model.Role{
		{Name: model.RoleAdmin, MenuPaths: []string{menu}},
		{Name: "change-limited", MenuPaths: []string{}, IsSuperadmin: true},
		{Name: "change-reader", MenuPaths: []string{menu}},
	} {
		require.NoError(t, a.s.RoleModel.Insert(ctx, role))
	}
	operator, admin := a.account(t, "change-admin", model.RoleAdmin)
	_, noMenu := a.account(t, "change-limited", "change-limited")
	_, reader := a.account(t, "change-reader", "change-reader")

	const history = "risk_resolution_history"
	const marker = "private-change-fixture"
	type records map[primitive.ObjectID]bson.Raw
	snapshot := func(t *testing.T) map[string]records {
		t.Helper()
		all := make(map[string]records)
		for _, name := range []string{"dirscan_result", "vul", history} {
			cur, err := a.s.MongoDB.Collection(name).Find(ctx, bson.M{})
			require.NoError(t, err)
			var rows []bson.Raw
			require.NoError(t, cur.All(ctx, &rows))
			all[name] = records{}
			for _, row := range rows {
				all[name][row.Lookup("_id").ObjectID()] = row
			}
		}
		return all
	}
	for _, path := range []string{
		"dirscan/result/delete", "dirscan/result/batchDelete", "vul/delete", "vul/batchDelete", "vul/updateStatus",
	} {
		t.Run(path, func(t *testing.T) {
			collection := "dirscan_result"
			if strings.HasPrefix(path, "vul/") {
				collection = "vul"
			}
			batch := strings.HasSuffix(path, "/batchDelete")
			update := path == "vul/updateStatus"
			first, second, untouched := primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()
			at := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
			for _, id := range []primitive.ObjectID{first, second, untouched} {
				doc := bson.M{"_id": id, "response": marker + "-body"}
				if collection == "vul" {
					doc["status"] = "open"
					doc["resolution_events"] = bson.A{bson.M{
						"status": "open", "at": at, "decision": bson.M{"actor": "prior", "remark": marker},
					}}
				}
				_, err := a.s.MongoDB.Collection(collection).InsertOne(ctx, doc)
				require.NoError(t, err)
			}

			// Compare all rows and history, allowing only the selected changes.
			check := func(token, query string, body any, status, code int, changed ...primitive.ObjectID) {
				t.Helper()
				want := snapshot(t)
				var raw json.RawMessage
				a.check(t, token, http.MethodPost, "/api/v1/"+path+query, body, status, code, &raw)
				require.False(t, bytes.Contains(raw, []byte(marker)))
				var receipt struct {
					Deleted, DeletedCount, RequestedCount, Updated *int
				}
				require.NoError(t, json.Unmarshal(raw, &receipt))
				if code == 0 || code == 207 || code == 404 {
					switch {
					case update:
						require.Equal(t, new(len(changed)), receipt.Updated)
					case collection == "vul":
						requested := 1
						if batch {
							requested = 2
						}
						require.Equal(t, &requested, receipt.RequestedCount)
						require.Equal(t, new(len(changed)), receipt.DeletedCount)
					case batch:
						require.Equal(t, new(len(changed)), receipt.Deleted)
					}
				}
				got := snapshot(t)
				for _, id := range changed {
					if update {
						row := got[collection][id]
						require.Equal(t, "fixed", row.Lookup("status").StringValue())
						require.Equal(t, marker+"-body", row.Lookup("response").StringValue())
						require.Equal(t, operator.Id.Hex(), row.Lookup("disposition", "actor").StringValue())
						events, err := row.Lookup("resolution_events").Array().Values()
						require.NoError(t, err)
						require.Len(t, events, 2)
						require.Equal(t, want[collection][id].Lookup("resolution_events", "0"), events[0])
						require.Equal(t, "fixed", row.Lookup("resolution_events", "1", "status").StringValue())
						require.Equal(t, operator.Id.Hex(), row.Lookup("resolution_events", "1", "decision", "actor").StringValue())
						require.Equal(t, marker, row.Lookup("resolution_events", "1", "decision", "remark").StringValue())
						want[collection][id] = row
						continue
					}
					delete(want[collection], id)
					if collection == "vul" {
						retained := got[history][id]
						require.False(t, bytes.Contains(retained, []byte(marker)))
						require.EqualValues(t, 1, retained.Lookup("count").AsInt64())
						require.Equal(t, "open", retained.Lookup("resolution_events", "0", "status").StringValue())
						require.True(t, retained.Lookup("resolution_events", "0", "at").Time().Equal(at))
						require.Equal(t, "prior", retained.Lookup("resolution_events", "0", "decision", "actor").StringValue())
						want[history][id] = retained
					}
				}
				require.Equal(t, want, got)
				t.Logf("POST /api/v1/%s http=%d business=%d", path, status, code)
			}

			field, value, extra := "id", `"`+first.Hex()+`"`, ""
			if batch || update {
				field, value = "ids", "["+value+"]"
			}
			if update {
				extra = `,"status":"fixed","remark":"` + marker + `"`
			}
			form := func(v, suffix string) json.RawMessage {
				return json.RawMessage(`{"` + field + `":` + v + extra + suffix + "}")
			}
			valid := form(value, "")
			check("", "", valid, 401, 401)
			check(noMenu, "", valid, 403, 403)
			check(reader, "", valid, 403, 403)
			check(admin, "?"+field+"="+untouched.Hex(), valid, 200, 400)
			for _, body := range []json.RawMessage{
				form(value, `,"`+field+`":`+value),
				form(value, `,"`+strings.ToUpper(field)+`":`+value),
				form(value, `,"unknown":true`),
				form("null", ""),
				form("123", ""),
				json.RawMessage(`{}`),
			} {
				check(admin, "", body, 200, 400)
			}
			zero := primitive.NilObjectID.Hex()
			if batch || update {
				for _, bad := range []string{"bad", zero, first.Hex(), strings.ToUpper(first.Hex())} {
					check(admin, "", form(`["`+first.Hex()+`","`+bad+`"]`, ""), 200, 400)
				}
				check(admin, "", form("[]", ""), 200, 400)
				check(admin, "", form(`["`+first.Hex()+`",null]`, ""), 200, 400)
				check(admin, "", form(`"[\"`+first.Hex()+`\"]"`, ""), 200, 400)
			} else {
				check(admin, "", bson.M{"id": zero}, 200, 400)
				check(admin, "", bson.M{"id": "bad"}, 200, 400)
			}
			if update {
				for _, suffix := range []string{`,"status":"ignored"`, `,"owner":null`, `,"actor":"other"`} {
					check(admin, "", form(value, suffix), 200, 400)
				}
				check(admin, "", bson.M{"ids": []string{first.Hex()}, "status": "invalid"}, 200, 400)
				check(admin, "", valid, 200, 0, first)
				check(admin, "", valid, 200, 0)
				return
			}
			if batch {
				selection := bson.M{"ids": []string{first.Hex(), second.Hex()}}
				check(admin, "", selection, 200, 0, first, second)
				check(admin, "", selection, 200, 404)
				// Directory and risk receipts use different codes for partial deletion.
				partial := 0
				if collection == "vul" {
					partial = 207
				}
				check(admin, "", bson.M{"ids": []string{first.Hex(), untouched.Hex()}}, 200, partial, untouched)
				return
			}
			check(admin, "", valid, 200, 0, first)
			check(admin, "", valid, 200, 404)
		})
	}
}
