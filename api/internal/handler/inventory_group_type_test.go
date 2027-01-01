package handler

import (
	"net/http"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredInventoryGroupTypesMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx, rows := t.Context(), a.s.MongoDB.Collection("asset")
	_, admin := a.account(t, "group-owner", model.RoleSuperadmin)
	snapshot := func(t *testing.T) []bson.Raw {
		t.Helper()
		cur, err := rows.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var records []bson.Raw
		require.NoError(t, cur.All(ctx, &records))
		return records
	}
	for _, tc := range []struct {
		name, op string
		edit     bson.M
	}{
		{"host", "ip/delete", bson.M{"host": bson.A{"192.0.2.4", "192.0.2.5"}}},
		{"parent array", "ip/batchDelete", bson.M{"ip": bson.A{bson.M{"ipv4": bson.A{bson.M{"ip": "192.0.2.5"}}}}}},
		{"address object", "ip/delete", bson.M{"ip": bson.M{"ipv4": bson.M{"ip": "192.0.2.5"}}}},
		{"non-object address", "ip/delete", bson.M{"ip": bson.M{"ipv4": bson.A{"192.0.2.5"}}}},
		{"address array", "ip/batchDelete", bson.M{"ip": bson.M{"ipv6": bson.A{bson.M{"ip": bson.A{"", "2001:db8::5"}}}}}},
		{"icon array", "icon/batchDelete", bson.M{"icon_hash": bson.A{"one", "two"}}},
		{"mixed app array", "app/batchDelete", bson.M{"app": bson.A{"one", bson.M{"name": "two"}}}},
		{"category", "domain/delete", bson.M{"category": bson.A{"domain", "service"}}},
		{"source", "domain/batchDelete", bson.M{"category": "", "source": bson.A{"import", "other"}}},
		{"zero ID", "icon/batchDelete", bson.M{"_id": primitive.NilObjectID}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := primitive.NewObjectID()
			healthy := bson.M{"_id": key, "host": "192.0.2.4"}
			input := bson.M{"ip": "192.0.2.4"}
			switch tc.op {
			case "ip/batchDelete":
				input = bson.M{"ips": []string{"192.0.2.4"}}
			case "domain/delete", "domain/batchDelete":
				healthy["host"], healthy["category"] = "sample.invalid", "domain"
				input = bson.M{"id": key.Hex()}
				if tc.op == "domain/batchDelete" {
					input = bson.M{"ids": []string{key.Hex()}}
				}
			case "app/batchDelete", "icon/batchDelete":
				healthy["app"], healthy["icon_hash"] = bson.A{"one", "other"}, "one"
				input = bson.M{"ids": []string{"one"}}
			}
			broken := bson.M{"_id": primitive.NewObjectID(), "host": healthy["host"]}
			if tc.op == "icon/batchDelete" {
				broken["icon_hash"] = "one"
			}
			for field, value := range tc.edit {
				broken[field] = value
			}
			_, err := rows.InsertMany(ctx, []any{healthy, broken})
			require.NoError(t, err)
			t.Cleanup(func() {
				_, err := rows.DeleteMany(ctx, bson.M{"_id": bson.M{"$in": bson.A{key, broken["_id"]}}})
				require.NoError(t, err)
			})
			before := snapshot(t)
			path := "/api/v1/asset/" + tc.op
			var resp types.BaseResp
			a.check(t, admin, http.MethodPost, path, input, http.StatusOK, 409, &resp)
			t.Logf("POST %s http=200 business=%d", path, resp.Code)
			require.Equal(t, before, snapshot(t))
		})
	}
}
