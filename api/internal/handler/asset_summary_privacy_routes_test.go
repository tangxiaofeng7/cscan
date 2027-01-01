package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredAssetSummaryPrivacyMongo(t *testing.T) {
	api := newManagementAPI(t)
	for _, role := range []*model.Role{
		{Name: "summary-reader", MenuPaths: []string{"/asset-management/space-search"}},
		{Name: "summary-limited", MenuPaths: []string{}},
	} {
		require.NoError(t, api.s.RoleModel.Insert(t.Context(), role))
	}
	_, reader := api.account(t, "summary-viewer", "summary-reader")
	_, denied := api.account(t, "summary-other", "summary-limited")

	// Inert stored summaries only. Keep private values distinct from the visible labels.
	const marker, other = "private-summary-marker", "unrelated.invalid"
	id := primitive.NewObjectID()
	db := api.s.MongoDB
	for _, host := range []string{"summary.invalid", other} {
		insert := func(name string, doc bson.M) {
			t.Helper()
			doc["authority"], doc["host"], doc["port"] = host, host, 0
			_, err := db.Collection(name).InsertOne(t.Context(), doc)
			require.NoError(t, err)
		}
		asset := bson.M{"body": marker, "header": marker, "banner": marker, "screenshot": marker}
		if host != other {
			asset["_id"], asset["app"] = id, bson.A{"Stored app", "Stored app", "Another app"}
		}
		insert("asset", asset)
		insert("dirscan_result", bson.M{"title": host, "request": marker, "response": marker})
		insert("vul", bson.M{
			"pocfile": host, "extra": "apiKey=" + marker, "request": marker, "response": marker,
			"curl_command": marker, "result": marker, "extracted_results": bson.A{marker},
		})
		insert("scanresult", bson.M{"findings": bson.A{bson.M{
			"id": "stored", "title": host, "evidence": marker, "metadata": bson.M{"private": marker},
		}}})
	}
	snapshot := func(t *testing.T) map[string][]bson.Raw {
		t.Helper()
		records := make(map[string][]bson.Raw)
		for _, name := range []string{"asset", "dirscan_result", "vul", "scanresult"} {
			cur, err := db.Collection(name).Find(t.Context(), bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
			require.NoError(t, err)
			var docs []bson.Raw
			require.NoError(t, cur.All(t.Context(), &docs))
			records[name] = docs
		}
		return records
	}
	before := snapshot(t)
	for _, path := range []string{"asset/exposures", "asset/fingerprints/list", "assets/dirscans", "assets/vulnscans", "assets/withScans"} {
		t.Run(path, func(t *testing.T) {
			var logs bytes.Buffer
			old := logx.Reset()
			defer logx.SetWriter(old)
			logx.SetWriter(logx.NewWriter(&logs))
			check := func(token string, input bson.M, status, code int) {
				t.Helper()
				var raw json.RawMessage
				api.check(t, token, http.MethodPost, "/api/v1/"+path, input, status, code, &raw)
				for _, needle := range []string{marker, other, "invalid-summary-id"} {
					require.False(t, bytes.Contains(raw, []byte(needle)))
					require.False(t, bytes.Contains(logs.Bytes(), []byte(needle)))
				}
				if assetID, ok := input["assetId"].(string); ok {
					require.False(t, bytes.Contains(logs.Bytes(), []byte(assetID)), "asset ID logged")
				}
				switch {
				case code != 0:
					for _, needle := range []string{id.Hex(), "summary.invalid", "Stored app"} {
						require.False(t, bytes.Contains(raw, []byte(needle)))
					}
				case path == "asset/fingerprints/list":
					var reply types.AssetFingerprintsListResp
					require.NoError(t, json.Unmarshal(raw, &reply))
					require.Equal(t, []string{"Another app", "Stored app"}, reply.List)
				case path == "assets/withScans":
					var reply types.AssetsWithScansResp
					require.NoError(t, json.Unmarshal(raw, &reply))
					require.EqualValues(t, 1, reply.Total)
					require.Len(t, reply.List, 1)
					require.Equal(t, id.Hex(), reply.List[0].Asset.Id)
					require.EqualValues(t, 1, reply.List[0].DirScanCount)
					require.EqualValues(t, 1, reply.List[0].VulnScanCount)
				case path == "asset/exposures":
					var reply types.AssetExposuresResp
					require.NoError(t, json.Unmarshal(raw, &reply))
					require.Len(t, reply.DirScanResults, 1)
					require.Len(t, reply.VulnResults, 1)
					require.Equal(t, "summary.invalid", reply.DirScanResults[0].Title)
					require.Equal(t, "summary.invalid", reply.VulnResults[0].Name)
				default:
					var reply struct {
						Total   int
						Results []map[string]any
					}
					require.NoError(t, json.Unmarshal(raw, &reply))
					require.Equal(t, 1, reply.Total)
					require.Len(t, reply.Results, 1)
					field := map[string]string{"assets/dirscans": "title", "assets/vulnscans": "name"}[path]
					require.Equal(t, "summary.invalid", reply.Results[0][field])
				}
				require.True(t, reflect.DeepEqual(before, snapshot(t)), "read changed stored records")
				t.Logf("POST /api/v1/%s http=%d business=%d", path, status, code)
			}
			input := bson.M{"assetId": id.Hex()}
			switch path {
			case "asset/fingerprints/list":
				input = bson.M{"limit": 10}
			case "assets/withScans":
				input = bson.M{"query": "summary.invalid", "page": 1, "pageSize": 10}
			default:
				check(reader, bson.M{"assetId": "invalid-summary-id"}, 200, 400)
				check(reader, bson.M{"assetId": primitive.NewObjectID().Hex()}, 200, 404)
			}
			check(reader, input, 200, 0)
			check(denied, input, 403, 403)
			check("", input, 401, 401)
		})
	}
}

func TestRegisteredAssetSummaryBoundsMongo(t *testing.T) {
	api := newManagementAPI(t)
	_, reader := api.account(t, "summary-boundary", model.RoleSuperadmin)
	ctx, db := t.Context(), api.s.MongoDB
	id := primitive.NewObjectID()
	const host = "shared.invalid"
	_, err := db.Collection("asset").InsertOne(ctx, bson.M{"_id": id, "host": host, "port": 443, "authority": "selected.invalid"})
	require.NoError(t, err)
	for _, name := range []string{"dirscan_result", "vul", "scanresult"} {
		rows := make([]any, 0, 104)
		for i := 0; i <= 103; i++ {
			// The newest row has an explicit different authority. The rest are legacy rows.
			title := fmt.Sprintf("record-%03d", i)
			at := time.Unix(int64(i+1), 0).UTC()
			row := bson.M{
				"host": host, "port": 443, "title": title, "pocfile": title, "create_time": at, "scan_time": at,
				"findings": bson.A{bson.M{"title": title}},
			}
			if i == 103 {
				row["authority"] = "unrelated.invalid"
			}
			rows = append(rows, row)
		}
		_, err := db.Collection(name).InsertMany(ctx, rows)
		require.NoError(t, err)
	}
	var combined types.AssetExposuresResp
	api.post(t, reader, "asset/exposures", bson.M{"assetId": id.Hex()}, 0, &combined)
	require.Len(t, combined.DirScanResults, 100)
	require.Len(t, combined.VulnResults, 100)
	require.Equal(t, "record-102", combined.DirScanResults[0].Title)
	require.Equal(t, "record-102", combined.VulnResults[0].Name)
	t.Log("POST /api/v1/asset/exposures http=200 business=0")
	var summary types.AssetsWithScansResp
	api.post(t, reader, "assets/withScans", bson.M{"host": host}, 0, &summary)
	require.Len(t, summary.List, 1)
	require.EqualValues(t, 103, summary.List[0].DirScanCount)
	require.EqualValues(t, 103, summary.List[0].VulnScanCount)
	t.Log("POST /api/v1/assets/withScans http=200 business=0")
	for _, path := range []string{"assets/dirscans", "assets/vulnscans"} {
		t.Run(path, func(t *testing.T) {
			field := "title"
			if path == "assets/vulnscans" {
				field = "name"
			}
			for _, page := range []struct{ offset, limit, size int }{{1, 2, 2}, {0, 200, 100}, {101, 5, 2}, {103, 5, 0}} {
				var out struct {
					Total   int
					Results []map[string]any
				}
				api.post(t, reader, path, bson.M{"assetId": id.Hex(), "offset": page.offset, "limit": page.limit}, 0, &out)
				require.Equal(t, 103, out.Total)
				require.Len(t, out.Results, page.size)
				for i, row := range out.Results {
					require.Equal(t, fmt.Sprintf("record-%03d", 102-page.offset-i), row[field])
				}
				t.Logf("POST /api/v1/%s http=200 business=0", path)
			}
		})
	}
}

func TestRegisteredAssetSummaryFailureMongo(t *testing.T) {
	api := newManagementAPI(t)
	_, reader := api.account(t, "asset-summary-owner", model.RoleSuperadmin)
	const host = "summary-error.invalid"
	ctx := t.Context()
	db := api.s.MongoDB
	id := primitive.NewObjectID()
	_, err := db.Collection("asset").InsertOne(ctx, bson.M{"_id": id, "host": host, "port": 443, "authority": host})
	require.NoError(t, err)
	for _, tc := range []struct{ collection, field, route string }{
		{"dirscan_result", "status_code", "asset/exposures"},
		{"vul", "severity", "asset/exposures"},
		{"dirscan_result", "scan_time", "assets/withScans"},
		{"scanresult", "scan_time", "assets/withScans"},
	} {
		t.Run(tc.collection+"/"+tc.field, func(t *testing.T) {
			const marker = "private-decode-error"
			collection := db.Collection(tc.collection)
			inserted, err := collection.InsertOne(ctx, bson.M{
				"host": host, "port": 443, "authority": host, tc.field: bson.M{"private": marker},
			})
			require.NoError(t, err)
			defer func() {
				_, err := collection.DeleteOne(ctx, bson.M{"_id": inserted.InsertedID})
				require.NoError(t, err)
			}()
			input := bson.M{"assetId": id.Hex()}
			if tc.route == "assets/withScans" {
				input = bson.M{"page": 1, "pageSize": 10}
			}
			var raw json.RawMessage
			api.post(t, reader, tc.route, input, 500, &raw)
			for _, value := range []string{marker, host, id.Hex()} {
				require.False(t, bytes.Contains(raw, []byte(value)))
			}
			t.Logf("POST /api/v1/%s http=200 business=500", tc.route)
		})
	}
}
