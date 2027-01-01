package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestInventoryGroupScopeMongo(t *testing.T) {
	api := newManagementAPI(t)
	ctx := t.Context()
	_, admin := api.account(t, "group-manager", model.RoleSuperadmin)
	records := api.s.MongoDB.Collection("asset")
	a, b := primitive.NewObjectID().Hex(), primitive.NewObjectID().Hex()
	for _, op := range []string{"domain/delete", "domain/batchDelete", "ip/delete", "ip/batchDelete", "app/batchDelete", "icon/batchDelete"} {
		for _, scope := range []string{"mixed", "one", "unassigned", "absent"} {
			t.Run(op+"/"+scope, func(t *testing.T) {
				ids := []primitive.ObjectID{primitive.NewObjectID(), primitive.NewObjectID(), primitive.NewObjectID()}
				key := ids[0].Hex()
				owners := []string{a, b, ""}
				selected := 0
				args := bson.M{}
				want := 0
				switch scope {
				case "mixed":
					want = 409
				case "one":
					args["orgId"] = a
				case "unassigned":
					selected, args["orgId"] = 2, ""
				case "absent":
					args["orgId"], want = primitive.NewObjectID().Hex(), 404
				}
				const ip = "192.0.2.44"
				switch op {
				case "domain/delete":
					args["id"] = ids[selected].Hex()
				case "domain/batchDelete":
					args["ids"] = []string{ids[selected].Hex()}
				case "ip/delete":
					args["ip"] = ip
				case "ip/batchDelete":
					args["ips"] = []string{ip}
				default:
					args["ids"] = []string{key}
				}
				defer func() {
					_, err := records.DeleteMany(ctx, bson.M{"_id": bson.M{"$in": ids}})
					require.NoError(t, err)
				}()
				original := make([]bson.Raw, len(ids))
				for i, id := range ids {
					row := bson.M{"_id": id, "category": "domain", "host": key + ".invalid", "app": bson.A{key}, "icon_hash": key}
					if strings.HasPrefix(op, "ip/") {
						row["host"] = ip
					}
					if owners[i] != "" {
						row["org_id"] = owners[i]
					}
					_, err := records.InsertOne(ctx, row)
					require.NoError(t, err)
					original[i], err = records.FindOne(ctx, bson.M{"_id": id}).Raw()
					require.NoError(t, err)
				}
				api.post(t, admin, "asset/"+op, args, want, nil)
				for i, id := range ids {
					filter := bson.M{"_id": id}
					if want == 0 && selected == i {
						n, err := records.CountDocuments(ctx, filter)
						require.NoError(t, err)
						require.Zero(t, n)
						continue
					}
					after, err := records.FindOne(ctx, filter).Raw()
					require.NoError(t, err)
					require.Equal(t, original[i], after)
				}
			})
		}
	}
}

func TestInventoryCleanupAmbiguousFormsMongo(t *testing.T) {
	api := newManagementAPI(t)
	_, admin := api.account(t, "cleanup-manager", model.RoleSuperadmin)
	ctx := t.Context()
	rows := api.s.MongoDB.Collection("asset")
	meta := api.s.MongoDB.Collection("asset_target_meta")
	for _, tc := range []struct{ path, body string }{
		{"app/batchDelete", `{"ids":["KEY"],"orgId":"A","orgId":"B"}`},
		{"icon/batchDelete", `{"ids":["KEY"],"orgId":null}`},
		{"ip/delete", `{"ip":"192.0.2.7","orgID":"A"}`},
		{"ip/batchDelete", `{"ips":["192.0.2.7"],"orgId":" "}`},
		{"domain/batchDelete", `{"ids":["KEY"],"org_id":"A"}`},
		{"domain/delete", `{"id":"KEY"}{}`},
		{"delete", `{"id":"KEY","id":"KEY"}`},
		{"batchDelete", `{"ids":["KEY"]}true`},
		{"site/delete", `{"id":"KEY","ID":"KEY"}`},
		{"site/batchDelete", `{"ids":["KEY"],"ids":["KEY"]}`},
		{"target/delete/review", `{"targetId":"domain:KEY.invalid","confirm":false,"confirm":true}`},
		{"target/delete/review", `{"targetId":"domain:KEY.invalid","confirm":true,"restore":null}`},
		{"target/delete/review", `{"targetId":"domain:KEY.invalid","confirm":true,"expected":{"asset":null}}`},
		{"app/batchDelete", `{"ids":["KEY",null]}`},
		{"ip/batchDelete", `{"ips":["192.0.2.7"],"orgId":false}`},
		{"delete", `{"id":"KEY","orgId":"A"}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			id := primitive.NewObjectID()
			key := id.Hex()
			row := bson.M{"_id": id, "category": "domain", "host": key + ".invalid", "app": bson.A{key}, "icon_hash": key, "is_http": true}
			if strings.HasPrefix(tc.path, "ip/") {
				row["host"] = "192.0.2.7"
			}
			_, err := rows.InsertOne(ctx, row)
			require.NoError(t, err)
			defer func() {
				_, err := rows.DeleteOne(ctx, bson.M{"_id": id})
				require.NoError(t, err)
			}()
			target := "domain:" + key + ".invalid"
			_, err = meta.InsertOne(ctx, bson.M{"_id": target, "archived": false})
			require.NoError(t, err)
			body := strings.ReplaceAll(tc.body, "KEY", key)
			request := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/asset/"+tc.path, strings.NewReader(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer "+admin)
			w := httptest.NewRecorder()
			api.app.Serve(w, request)
			require.Equal(t, 200, w.Code)
			require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
			var reply struct{ Code int }
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
			require.Equal(t, 400, reply.Code)
			require.NoError(t, rows.FindOne(ctx, row).Err())
			require.NoError(t, meta.FindOne(ctx, bson.M{"_id": target, "archived": false}).Err())
		})
	}
}
