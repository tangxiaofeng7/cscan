package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRegisteredStoredRecordReadsMongo(t *testing.T) {
	a := newManagementAPI(t)
	for _, role := range []*model.Role{
		{Name: "stored-reader", MenuPaths: []string{"/asset-management/space-search"}},
		{Name: "stored-none", MenuPaths: []string{}},
	} {
		require.NoError(t, a.s.RoleModel.Insert(t.Context(), role))
	}
	_, reader := a.account(t, "record-reader", "stored-reader")
	_, denied := a.account(t, "record-limited", "stored-none")

	for _, tc := range []struct{ collection, prefix string }{
		{"dirscan_result", "dirscan/result"},
		{"jsfinder", "jsfinder"},
		{"vul", "vul"},
	} {
		t.Run(tc.collection, func(t *testing.T) {
			// Seed stored records directly. Each detail field has a distinct
			// marker so a value copied under another key is still detected.
			id := primitive.NewObjectID()
			const invalid = "private-invalid-identifier"
			const marker = "stored-detail-only-"
			doc := bson.M{
				"_id": id, "authority": "stored.invalid", "host": "stored.invalid",
				"request": marker + "request", "response": marker + "response",
			}
			if tc.collection == "dirscan_result" {
				doc["status_code"] = 200
			} else {
				doc["severity"] = "high"
				doc["curl_command"] = marker + "command"
				if tc.collection == "jsfinder" {
					doc["result"] = marker + "result"
					doc["extracted_results"] = []string{marker + "extracted"}
				} else {
					doc["remediation"] = marker + "remediation"
				}
			}
			coll := a.s.MongoDB.Collection(tc.collection)
			_, err := coll.InsertOne(t.Context(), doc)
			require.NoError(t, err)
			snapshot := func(id primitive.ObjectID) bson.Raw {
				t.Helper()
				raw, err := coll.FindOne(t.Context(), bson.M{"_id": id}).Raw()
				require.NoError(t, err)
				return raw
			}
			original := snapshot(id)
			check := func(token, action string, input bson.M, status, code int) {
				t.Helper()
				path := tc.prefix + "/" + action
				var raw json.RawMessage
				a.check(t, token, http.MethodPost, "/api/v1/"+path, input, status, code, &raw)
				var reply struct {
					Total int
					High  int
					Stat  map[string]int
					List  []map[string]any
					Data  map[string]any
				}
				require.NoError(t, json.Unmarshal(raw, &reply))
				require.False(t, bytes.Contains(raw, []byte(invalid)))
				if code != 0 || action != "detail" {
					require.False(t, bytes.Contains(raw, []byte(marker)))
				}
				switch {
				case code != 0:
					require.Empty(t, reply.List)
					require.Empty(t, reply.Data)
					require.Empty(t, reply.Stat)
					require.Zero(t, reply.Total)
					require.False(t, bytes.Contains(raw, []byte(id.Hex())))
					if supplied, ok := input["id"].(string); ok {
						require.False(t, bytes.Contains(raw, []byte(supplied)))
					}
				case action == "list":
					require.Equal(t, 1, reply.Total)
					require.Len(t, reply.List, 1)
					row := reply.List[0]
					require.Equal(t, id.Hex(), row["id"])
					require.Equal(t, doc["authority"], row["authority"])
					for _, key := range []string{"request", "response", "curlCommand", "curl_command", "evidence"} {
						require.NotContains(t, row, key)
					}
				case action == "detail":
					require.Equal(t, id.Hex(), reply.Data["id"])
					require.Equal(t, doc["authority"], reply.Data["authority"])
					fields := reply.Data
					switch tc.collection {
					case "jsfinder":
						require.Equal(t, doc["result"], fields["result"])
						require.Equal(t, []any{marker + "extracted"}, fields["extractedResults"])
					case "vul":
						require.Equal(t, doc["remediation"], fields["remediation"])
						var ok bool
						fields, ok = reply.Data["evidence"].(map[string]any)
						require.True(t, ok)
					}
					require.Equal(t, doc["request"], fields["request"])
					require.Equal(t, doc["response"], fields["response"])
					if tc.collection != "dirscan_result" {
						require.Equal(t, doc["curl_command"], fields["curlCommand"])
					}
				case tc.collection == "dirscan_result":
					require.Equal(t, 1, reply.Stat["total"])
					require.Equal(t, 1, reply.Stat["status_2xx"])
				default:
					require.Equal(t, 1, reply.Total)
					require.Equal(t, 1, reply.High)
				}
				require.True(t, bytes.Equal(original, snapshot(id)), "read changed stored record")
				t.Logf("POST /api/v1/%s http=%d business=%d", path, status, code)
			}
			read := func(action string, input bson.M) {
				t.Helper()
				check(reader, action, input, 200, 0)
				check(denied, action, input, 403, 403)
			}
			read("list", bson.M{})
			check(reader, "list", bson.M{"targetId": invalid}, 200, 400)
			read("detail", bson.M{"id": id.Hex()})
			check(reader, "detail", bson.M{"id": invalid}, 200, 400)
			check(reader, "detail", bson.M{"id": primitive.NewObjectID().Hex()}, 200, 404)
			if tc.collection != "jsfinder" {
				read("stat", bson.M{})
			}
			if tc.collection == "vul" {
				check(reader, "stat", bson.M{"targetId": invalid}, 200, 400)
			}
			// A stored record that fails to decode must not look like a missing record.
			broken := primitive.NewObjectID()
			_, err = coll.InsertOne(t.Context(), bson.M{"_id": broken, "authority": bson.M{"bad": marker}})
			require.NoError(t, err)
			before := snapshot(broken)
			check(reader, "detail", bson.M{"id": broken.Hex()}, 200, 503)
			require.Equal(t, before, snapshot(broken))
		})
	}
}
