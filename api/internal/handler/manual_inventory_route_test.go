package handler

import (
	"maps"
	"net/http"
	"strings"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestManualInventoryRoutesMongo(t *testing.T) {
	api := newManagementAPI(t)
	ctx := t.Context()
	db := api.s.MongoDB
	const inventory = "/asset-management/space-search"
	for _, role := range []model.Role{
		{Name: model.RoleAdmin, MenuPaths: []string{inventory}},
		{Name: "manual-reader", MenuPaths: []string{inventory}},
		{Name: "manual-other", IsSuperadmin: true, MenuPaths: []string{"/dashboard"}},
	} {
		require.NoError(t, api.s.RoleModel.Insert(ctx, &role))
	}
	_, admin := api.account(t, "manual-manager", model.RoleAdmin)
	_, reader := api.account(t, "manual-viewer", "manual-reader")
	_, other := api.account(t, "manual-no-menu", "manual-other")
	for _, name := range []string{"asset_history", "asset_target_meta"} {
		require.NoError(t, db.CreateCollection(ctx, name))
	}
	snapshot := func(t *testing.T) map[string][]bson.Raw {
		t.Helper()
		state := map[string][]bson.Raw{}
		for _, name := range []string{"asset", "asset_history", "asset_target_meta"} {
			cur, err := db.Collection(name).Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
			require.NoError(t, err)
			var rows []bson.Raw
			require.NoError(t, cur.All(ctx, &rows))
			state[name] = rows
		}
		return state
	}
	t.Run("required-fields", func(t *testing.T) {
		// Explicit empty values are different from an omitted field on creation.
		full := bson.M{
			"host": "manual-empty.invalid", "port": 443, "protocol": "", "title": "",
			"labels": []string{}, "memo": "",
		}
		before := snapshot(t)
		for _, field := range []string{"protocol", "title", "labels", "memo"} {
			incomplete := maps.Clone(full)
			delete(incomplete, field)
			api.post(t, admin, "asset/save", incomplete, 400, nil)
			require.Equal(t, before, snapshot(t), field)
		}
		api.post(t, admin, "asset/save", full, 0, nil)
		after := snapshot(t)
		for name, rows := range after {
			require.Len(t, rows, 1, name)
		}
	})
	t.Run("consistent-address", func(t *testing.T) {
		form := bson.M{"port": 443, "protocol": "https", "title": "Same", "labels": []string{}, "memo": ""}
		before := snapshot(t)
		for _, host := range []string{"192.0.2", "192.000.002.032", "192.0.2.999"} {
			form["host"] = host
			api.post(t, admin, "asset/save", form, 400, nil)
			require.Equal(t, before, snapshot(t))
		}
		for _, host := range []string{"Ledger.Example.org", "LEDGER.example.org", "ledger.example.org"} {
			form["host"] = host
			api.post(t, admin, "asset/save", form, 0, nil)
		}
		for name, rows := range snapshot(t) {
			require.Len(t, rows, len(before[name])+1, name)
		}
		require.NoError(t, db.Collection("asset").FindOne(ctx, bson.M{"host": "ledger.example.org"}).Err())
	})
	for _, action := range []string{"create", "edit", "addLabel", "removeLabel", "updateLabels", "metadata"} {
		t.Run(action, func(t *testing.T) {
			host := "manual-" + strings.ToLower(action) + ".invalid"
			full := bson.M{
				"host": host, "port": 443, "protocol": "https", "title": "Original",
				"labels": []string{"initial"}, "memo": "keep",
			}
			partial := bson.M{"host": host, "port": 443, "title": "Edited"}
			before := snapshot(t)
			api.post(t, admin, "asset/save", partial, 400, nil)
			require.Equal(t, before, snapshot(t))

			load := func() model.Asset {
				t.Helper()
				var row model.Asset
				require.NoError(t, db.Collection("asset").FindOne(ctx, bson.M{"host": host, "port": 443}).Decode(&row))
				return row
			}
			path, payload := "asset/save", full
			wantTitle, wantLabels := "Original", []string{"initial"}
			var prior int64
			if action != "create" && action != "metadata" {
				api.post(t, admin, "asset/save", full, 0, nil)
				id := load().Id.Hex()
				prior = 1
				switch action {
				case "edit":
					payload, wantTitle = partial, "Edited"
				case "addLabel":
					wantLabels = []string{"initial", "next"}
					path, payload = "asset/addLabel", bson.M{"id": id, "label": "next"}
				case "removeLabel":
					wantLabels = []string{}
					path, payload = "asset/removeLabel", bson.M{"id": id, "label": "initial"}
				case "updateLabels":
					wantLabels = []string{"replacement"}
					path, payload = "asset/updateLabels", bson.M{"id": id, "labels": wantLabels}
				}
			}

			// Exercise the actual route policy independently of a storage error.
			before = snapshot(t)
			for _, token := range []string{reader, other} {
				api.check(t, token, http.MethodPost, "/api/v1/"+path, payload, 403, 403, nil)
				require.Equal(t, before, snapshot(t))
			}
			blocked := "asset_history"
			if action == "metadata" {
				blocked = "asset_target_meta"
			}
			validate := func(rule bson.M) {
				t.Helper()
				require.NoError(t, db.RunCommand(ctx, bson.D{
					{Key: "collMod", Value: blocked}, {Key: "validator", Value: rule},
				}).Err())
			}
			validate(bson.M{"blocked_fixture": true})
			t.Cleanup(func() { validate(bson.M{}) })
			var failure types.BaseResp
			api.post(t, admin, path, payload, 500, &failure)
			require.Contains(t, failure.Msg, "历史")
			require.NotContains(t, failure.Msg, "blocked_fixture")
			row := load()
			require.Equal(t, "manual", row.Source)
			require.Equal(t, "https", row.Service)
			require.Equal(t, "keep", row.Memo)
			require.Equal(t, wantTitle, row.Title)
			require.Equal(t, wantLabels, row.Labels)
			require.NotNil(t, row.PendingManual)
			event := *row.PendingManual
			require.False(t, event.Id.IsZero())
			require.Equal(t, row.Id.Hex(), event.AssetId)
			if action == "edit" {
				require.Equal(t, "Original", event.Title)
				require.Equal(t, []model.FieldChange{{Field: "title", OldValue: "Original", NewValue: "Edited"}}, event.Changes)
			}
			kind, value := model.ResolveAssetTarget(row.Host, row.Domain)
			parentID := model.EncodeTargetID(kind, value)
			if action == "metadata" {
				require.NoError(t, db.Collection("asset_history").FindOne(ctx, bson.M{"_id": event.Id}).Err())
				parent, err := api.s.GetAssetTargetMetaModel().FindByID(ctx, parentID)
				require.NoError(t, err)
				require.Nil(t, parent)
			}
			pending := snapshot(t)
			api.post(t, admin, path, payload, 500, nil)
			require.Equal(t, pending, snapshot(t))

			validate(bson.M{})
			if action == "metadata" {
				// A label no-op can finish the original save without duplicating
				// the already durable history or losing its parent labels.
				api.post(t, admin, "asset/addLabel", bson.M{"id": row.Id.Hex(), "label": "initial"}, 0, nil)
				require.Nil(t, load().PendingManual)
				parent, err := api.s.GetAssetTargetMetaModel().FindByID(ctx, parentID)
				require.NoError(t, err)
				require.NotNil(t, parent)
				require.Equal(t, []string{"initial"}, parent.Labels)
			}
			for range 2 {
				api.post(t, admin, path, payload, 0, nil)
			}
			after := load()
			require.Nil(t, after.PendingManual)
			row.PendingManual = nil
			require.Equal(t, row, after)
			count, err := db.Collection("asset_history").CountDocuments(ctx, bson.M{"assetId": row.Id.Hex()})
			require.NoError(t, err)
			require.Equal(t, prior+1, count)
			var saved model.AssetHistory
			require.NoError(t, db.Collection("asset_history").FindOne(ctx, bson.M{"_id": event.Id}).Decode(&saved))
			event.ManualTarget = nil
			require.Equal(t, event, saved)
			parent, err := api.s.GetAssetTargetMetaModel().FindByID(ctx, parentID)
			require.NoError(t, err)
			require.NotNil(t, parent)
			require.Contains(t, parent.Labels, "initial")
			t.Logf("manual inventory POST %s denied=403 incomplete=400 pending=500 replay=0 history=%d", path, count)
		})
	}
}
