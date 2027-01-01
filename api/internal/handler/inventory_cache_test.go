package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/handler/asset"
	"cscan/api/internal/handler/dirscan"
	"cscan/api/internal/handler/jsfinder"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/cache"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestDirectoryRecordDeleteReceiptMongo(t *testing.T) {
	store := &svc.ServiceContext{MongoDB: testdb.Open(t)}
	coll := store.MongoDB.Collection("dirscan_result")
	first, second := primitive.NewObjectID(), primitive.NewObjectID()
	_, err := coll.InsertMany(t.Context(), []any{bson.M{"_id": first}, bson.M{"_id": second}})
	require.NoError(t, err)
	check := func(handler http.HandlerFunc, body any, code, deleted int) {
		t.Helper()
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(string(raw)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler(w, req)
		var result struct{ Code, Deleted int }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		require.Equal(t, code, result.Code)
		require.Equal(t, deleted, result.Deleted)
	}
	one, batch := dirscan.DirScanResultDeleteHandler(store), dirscan.DirScanResultBatchDeleteHandler(store)
	check(one, bson.M{"id": "bad"}, 400, 0)
	for _, other := range []string{"bad", first.Hex(), strings.ToUpper(first.Hex())} {
		check(batch, bson.M{"ids": []string{first.Hex(), other}}, 400, 0)
	}
	count, err := coll.CountDocuments(t.Context(), bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 2, count)
	check(one, bson.M{"id": first.Hex()}, 0, 0)
	check(one, bson.M{"id": first.Hex()}, 404, 0)
	ids := bson.M{"ids": []string{first.Hex(), second.Hex()}}
	check(batch, ids, 0, 1)
	check(batch, ids, 404, 0)
}

func TestInventorySensitiveListCacheMongo(t *testing.T) {
	store := &svc.ServiceContext{MongoDB: testdb.Open(t), QueryCache: cache.NewLocalCache(time.Minute)}
	t.Cleanup(store.QueryCache.Stop)
	_, err := store.MongoDB.Collection("jsfinder").InsertMany(t.Context(), []any{
		bson.M{"tags": bson.A{"js-file"}, "vul_name": "file"},
		bson.M{"tags": bson.A{"info-leak", "sensitive"}, "vul_name": "finding"},
	})
	require.NoError(t, err)
	list := jsfinder.JSFinderListHandler(store)
	read := func(body string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/jsfinder/list", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		list(rec, req)
		var page types.JSFinderListResp
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
		require.Zero(t, page.Code)
		require.EqualValues(t, want, page.Total)
		require.Len(t, page.List, want)
		if want == 1 {
			require.Equal(t, "finding", page.List[0].VulName)
		}
	}
	read(`{}`, 2)
	read(`{"sensitiveOnly":true}`, 1)
	read(`{"sensitiveOnly":false}`, 2)
	read(`{"sensitiveOnly":true}`, 1)
	read(`{"sensitiveOnly":true,"tags":"js-file"}`, 0)
}

func TestInventoryStatsAfterRecordChange(t *testing.T) {
	const one = `{"id":"000000000000000000000001"}`
	const two = `{"ids":["000000000000000000000001","000000000000000000000002"]}`
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name    string
		handler func(*svc.ServiceContext) http.HandlerFunc
		body    string
	}{
		{"inventory", asset.AssetDeleteHandler, one},
		{"inventory batch", asset.AssetBatchDeleteHandler, two},
		{"directory records", dirscan.DirScanResultDeleteHandler, one},
		{"directory records batch", dirscan.DirScanResultBatchDeleteHandler, two},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			store := &svc.ServiceContext{MongoDB: mt.DB, QueryCache: cache.NewLocalCache(time.Minute)}
			defer store.QueryCache.Stop()
			ok := mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1})
			mt.AddMockResponses(ok, ok)
			store.GetAssetModel()
			store.GetDirScanResultModel()
			mt.ClearMockResponses()
			keys := []string{"asset_stat", "asset_stat:sample", "asset_target_list:sample", "dashboard_summary"}
			for _, key := range keys {
				store.QueryCache.Set(key, 7)
			}
			call := func(reply bson.D) int {
				mt.AddMockResponses(reply)
				req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				tc.handler(store)(rec, req)
				var result struct{ Code int }
				require.NoError(mt, json.Unmarshal(rec.Body.Bytes(), &result))
				return result.Code
			}
			require.Equal(mt, 500, call(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 13, Message: "mock failure"})))
			for _, key := range keys {
				require.True(mt, store.QueryCache.Exists(key), key)
			}
			if tc.name != "inventory batch" {
				// A write with an unknown outcome must invalidate cached counts.
				require.Equal(mt, 500, call(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 8, Message: "unknown result"})))
				for _, key := range keys {
					require.False(mt, store.QueryCache.Exists(key), key)
					store.QueryCache.Set(key, 7)
				}
			}
			if tc.name == "inventory batch" {
				// 整批删除前先核对全部 ID，成功回执必须反映两条实际写入。
				mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".asset", mtest.FirstBatch, bson.D{{Key: "n", Value: int64(2)}}))
				require.Zero(mt, call(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 2})))
			} else {
				require.Zero(mt, call(ok))
			}
			for _, key := range keys {
				require.False(mt, store.QueryCache.Exists(key), key)
				next, err := store.QueryCache.GetOrSet(key, func() (any, error) { return 6, nil })
				require.NoError(mt, err)
				require.Equal(mt, 6, next, key)
			}
		})
	}
}
