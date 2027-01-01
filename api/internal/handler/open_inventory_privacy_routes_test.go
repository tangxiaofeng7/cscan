package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"cscan/internal/logprivacy"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRegisteredOpenInventoryPrivacyMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: "open-none", MenuPaths: []string{}}))
	_, limited := a.account(t, "inventory-limited", "open-none")
	_, admin := a.account(t, "inventory-owner", model.RoleSuperadmin)
	const host = "stored.invalid"
	const private = "private-open-inventory-"
	for _, collection := range []string{"asset", "cert"} {
		t.Run(collection, func(t *testing.T) {
			id := primitive.NewObjectID()
			doc := bson.M{"_id": id, "host": host, "port": 443, "authority": host + ":443"}
			if collection == "asset" {
				doc["title"] = "Stored title password=" + private + "title"
				doc["service"] = "https"
				doc["labels"] = bson.A{"ordinary", "apiKey=" + private + "label"}
				for _, key := range []string{"body", "header", "banner", "memo", "screenshot", "cert", "icon_hash"} {
					doc[key] = private + key
				}
			} else {
				doc["task_id"], doc["raw"] = private+"task", private+"raw"
				doc["sans"] = bson.A{host}
				for _, key := range []string{"subject", "issuer"} {
					doc[key] = bson.M{"common_name": host, "organization": "apiKey=" + private + key}
					doc[key+"_dn"] = "CN=" + host + " password=" + private + key + "-dn"
				}
			}
			coll := a.s.MongoDB.Collection(collection)
			_, err := coll.InsertOne(ctx, doc)
			require.NoError(t, err)
			snapshot := func() bson.Raw {
				t.Helper()
				row, err := coll.FindOne(ctx, bson.M{"_id": id}).Raw()
				require.NoError(t, err)
				return row
			}
			before := snapshot()
			check := func(route, token string, status, code int) {
				t.Helper()
				path := "/api/open/v1/" + strings.Replace(route, ":id", id.Hex(), 1)
				var raw json.RawMessage
				a.check(t, token, http.MethodGet, path, struct{}{}, status, code, &raw)
				require.False(t, bytes.Contains(raw, []byte(private)), "private field or credential returned")
				var reply struct{ Data map[string]any }
				require.NoError(t, json.Unmarshal(raw, &reply))
				row := reply.Data
				if code != 0 {
					require.Empty(t, row)
					require.False(t, bytes.Contains(raw, []byte(id.Hex())))
					require.False(t, bytes.Contains(raw, []byte(host)))
				} else {
					if !strings.HasSuffix(route, "/:id") {
						require.EqualValues(t, 1, row["total"])
						items, ok := row["items"].([]any)
						require.True(t, ok)
						require.Len(t, items, 1)
						row, ok = items[0].(map[string]any)
						require.True(t, ok)
					}
					require.Equal(t, id.Hex(), row["id"])
					require.Equal(t, host, row["host"])
					require.EqualValues(t, 443, row["port"])
					if collection == "asset" {
						require.Equal(t, "https", row["service"])
						require.Equal(t, logprivacy.Omitted, row["title"])
						require.Equal(t, []any{"ordinary", logprivacy.Omitted}, row["labels"])
						for _, key := range []string{"httpHeader", "httpBody", "banner", "memo", "screenshot", "cert", "iconHash"} {
							require.NotContains(t, row, key)
						}
					} else {
						require.NotContains(t, row, "taskId")
						require.NotContains(t, row, "raw")
						require.Equal(t, []any{host}, row["sans"])
						for _, key := range []string{"subject", "issuer"} {
							require.Equal(t, logprivacy.Omitted, row[key+"DN"])
							require.Equal(t, map[string]any{"commonName": host, "organization": logprivacy.Omitted}, row[key])
						}
					}
				}
				require.True(t, bytes.Equal(before, snapshot()), "read changed stored inventory")
				t.Logf("GET /api/open/v1/%s http=%d business=%d", route, status, code)
			}
			for _, route := range []string{collection + "s", collection + "s/:id"} {
				check(route, "", 401, 401)
				check(route, limited, 403, 403)
				check(route, admin, 200, 0)
			}
		})
	}
}
