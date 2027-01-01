package logic

import (
	"encoding/json"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/cache"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestInventoryOptionsScopeMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	s := &svc.ServiceContext{MongoDB: db, QueryCache: cache.NewLocalCache(time.Minute)}
	t.Cleanup(s.QueryCache.Stop)
	_, err := db.Collection("asset").InsertMany(ctx, []any{
		bson.M{"host": "a.test", "port": 80, "labels": []string{"own"}, "screenshot": ""},
		bson.M{"host": "B.A.test", "port": 443, "labels": []string{"child"}, "screenshot": "fixture"},
		bson.M{"host": "other-a.test", "port": 81, "labels": []string{"foreign"}, "screenshot": "fixture"},
		bson.M{"host": "192.0.2.3", "port": 82, "labels": []string{"single"}, "screenshot": ""},
	})
	require.NoError(t, err)
	logic := NewAssetFilterOptionsLogic(ctx, s)
	read := func(id, domain string, screenshot bool) *types.AssetFilterOptionsResp {
		t.Helper()
		// Exercise the wire names as well as the cache key. A silently ignored
		// field used to widen a scoped request to the entire inventory.
		raw, err := json.Marshal(map[string]any{"targetId": id, "domain": domain, "hasScreenshot": screenshot})
		require.NoError(t, err)
		var req types.AssetFilterOptionsReq
		require.NoError(t, json.Unmarshal(raw, &req))
		resp, err := logic.AssetFilterOptions(&req)
		require.NoError(t, err)
		return resp
	}
	for _, tc := range []struct {
		id, domain string
		screenshot bool
		ports      []int
		labels     []string
	}{
		{"", "", false, []int{80, 81, 82, 443}, []string{"child", "foreign", "own", "single"}},
		{"domain:a.test", "", false, []int{80, 443}, []string{"child", "own"}},
		{"domain:a.test", "", true, []int{443}, []string{"child"}},
		{"domain:a.test", "other", false, []int{}, []string{}},
		{"ip:192.0.2.3", "", false, []int{82}, []string{"single"}},
		{"domain:a.test", "", false, []int{80, 443}, []string{"child", "own"}},
	} {
		resp := read(tc.id, tc.domain, tc.screenshot)
		require.Zero(t, resp.Code)
		require.Equal(t, tc.ports, resp.Ports, tc.id)
		require.Equal(t, tc.labels, resp.Labels, tc.id)
		raw, err := json.Marshal(resp)
		require.NoError(t, err)
		var reply struct {
			ID string `json:"targetId"`
		}
		require.NoError(t, json.Unmarshal(raw, &reply))
		require.Equal(t, tc.id, reply.ID)
	}
	for _, id := range []string{"bad", "unknown:a.test", "domain:", " "} {
		resp := read(id, "", false)
		require.Equal(t, 400, resp.Code)
		require.Empty(t, resp.Ports)
	}
}
