package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredInventoryDeleteGuardMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx, db := t.Context(), a.s.MongoDB
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{
		Name: "inventory-viewer", MenuPaths: []string{"/asset-management/space-search"},
	}))
	_, viewer := a.account(t, "guard-viewer", "inventory-viewer")
	_, admin := a.account(t, "guard-admin", model.RoleSuperadmin)

	// Only compare synthetic notes in the disposable database. No request
	// authorizes a valid removal, including the archive-only cases.
	const marker = "private-inventory-note"
	snapshot := func(t *testing.T) map[string][]bson.Raw {
		t.Helper()
		state := make(map[string][]bson.Raw)
		for _, name := range []string{"asset", "asset_target_meta"} {
			cur, err := db.Collection(name).Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
			require.NoError(t, err)
			var rows []bson.Raw
			require.NoError(t, cur.All(ctx, &rows))
			state[name] = rows
		}
		return state
	}
	const review = "target/delete/review"
	for _, op := range []string{"delete", "batchDelete", review} {
		path := "/api/v1/asset/" + op
		check := func(t *testing.T, token, query string, body bson.M, status, code int) {
			t.Helper()
			before := snapshot(t)
			t.Cleanup(func() {
				require.True(t, reflect.DeepEqual(before, snapshot(t)), "rejected request changed stored metadata")
			})
			var raw json.RawMessage
			a.check(t, token, http.MethodPost, path+query, body, status, code, &raw)
			require.False(t, bytes.Contains(raw, []byte(marker)))
			t.Logf("POST %s http=%d business=%d", path, status, code)
		}
		t.Run(op+"/authentication precedes validation", func(t *testing.T) {
			check(t, "", "", bson.M{}, 401, 401)
			check(t, viewer, "", bson.M{}, 403, 403)
		})
		for _, mode := range []string{"conflicting query", "empty query", "invalid identity"} {
			t.Run(op+"/"+mode, func(t *testing.T) {
				id := primitive.NewObjectID()
				query := "?"
				if mode == "conflicting query" {
					query = "?id=" + primitive.NewObjectID().Hex()
					if op == "batchDelete" {
						query = "?ids=" + primitive.NewObjectID().Hex()
					} else if op == review {
						query = "?confirm=false"
					}
				} else if mode == "invalid identity" {
					query = ""
				}
				var body bson.M
				if op == review {
					key := "domain:" + id.Hex() + ".invalid"
					_, err := db.Collection("asset_target_meta").InsertOne(ctx, bson.M{"_id": key, "memo": marker})
					require.NoError(t, err)
					if mode == "invalid identity" {
						key = " " + key + "　"
					}
					body = bson.M{"targetId": key, "confirm": true}
				} else {
					assets := db.Collection("asset")
					_, err := assets.InsertOne(ctx, bson.M{"_id": id, "memo": marker})
					require.NoError(t, err)
					if op == "delete" {
						key := id.Hex()
						if mode == "invalid identity" {
							key = primitive.NilObjectID.Hex()
						}
						body = bson.M{"id": key}
					} else {
						ids := []string{id.Hex()}
						if mode == "invalid identity" {
							// A damaged row with an all-zero ID must not make the
							// mixed batch valid or permit deleting its healthy peer.
							_, err := assets.InsertOne(ctx, bson.M{"_id": primitive.NilObjectID, "memo": marker})
							require.NoError(t, err)
							ids = append(ids, primitive.NilObjectID.Hex())
						}
						body = bson.M{"ids": ids}
					}
				}
				check(t, admin, query, body, 200, 400)
			})
		}
	}
}
