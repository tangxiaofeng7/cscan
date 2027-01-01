package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestInventoryDetailsRouteMongo(t *testing.T) {
	api := newManagementAPI(t)
	const route = "asset/target/update"
	const path = "/api/v1/" + route
	const menu = "/asset-management/space-search"
	for _, name := range []string{model.RoleAdmin, "details-reader"} {
		role := &model.Role{Name: name, MenuPaths: []string{menu}}
		require.NoError(t, api.s.RoleModel.Insert(t.Context(), role))
	}
	manager, first := api.account(t, "details-manager", model.RoleAdmin)
	_, second := api.account(t, "details-peer", model.RoleAdmin)
	_, reader := api.account(t, "details-viewer", "details-reader")
	targets := api.s.MongoDB.Collection("asset_target_meta")
	seed := func(t *testing.T, legacy bool) string {
		t.Helper()
		name := primitive.NewObjectID().Hex() + ".invalid"
		id := "domain:" + name
		doc := bson.M{"_id": id, "target_type": "domain", "target_value": name,
			"registration": bson.M{"network": "internal"}}
		if !legacy {
			doc["labels"], doc["memo"], doc["color_tag"] = []string{"one", "two"}, "before", "blue"
		}
		_, err := targets.InsertOne(t.Context(), doc)
		require.NoError(t, err)
		return id
	}
	raw := func(t *testing.T, id string) bson.Raw {
		t.Helper()
		doc, err := targets.FindOne(t.Context(), bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		return doc
	}
	load := func(t *testing.T, id string) model.AssetTargetMeta {
		t.Helper()
		var item model.AssetTargetMeta
		require.NoError(t, bson.Unmarshal(raw(t, id), &item))
		return item
	}

	// Start both clients from the same original values. Keep assertions on
	// the test goroutine and check which response actually won the write.
	concurrent := func(t *testing.T, left, right bson.M) []int {
		t.Helper()
		start := make(chan struct{})
		var ready, done sync.WaitGroup
		ready.Add(2)
		responses := []*httptest.ResponseRecorder{httptest.NewRecorder(), httptest.NewRecorder()}
		for i, input := range []bson.M{left, right} {
			data, err := json.Marshal(input)
			require.NoError(t, err)
			req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path, bytes.NewReader(data))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+[]string{first, second}[i])
			done.Go(func() {
				ready.Done()
				<-start
				api.app.Serve(responses[i], req)
			})
		}
		ready.Wait()
		close(start)
		done.Wait()
		var codes []int
		for _, w := range responses {
			require.Equal(t, http.StatusOK, w.Code)
			require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
			var result struct{ Code *int }
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
			require.NotNil(t, result.Code)
			codes = append(codes, *result.Code)
		}
		t.Logf("concurrent business codes %v", codes)
		return codes
	}

	for _, tc := range []struct {
		field string
		old   any
		next  []any
	}{
		{"memo", "before", []any{"first memo", "second memo"}},
		{"colorTag", "blue", []any{"red", "green"}},
		{"labels", []string{"one", "two"}, []any{[]string{"first"}, []string{"second"}}},
	} {
		t.Run("same_field/"+tc.field, func(t *testing.T) {
			id := seed(t, false)
			request := func(i int) bson.M {
				return bson.M{"targetId": id, tc.field: tc.next[i], "expected": bson.M{tc.field: tc.old}}
			}
			codes := concurrent(t, request(0), request(1))
			got := load(t, id)
			fields := bson.M{"labels": got.Labels, "memo": got.Memo, "colorTag": got.ColorTag}
			require.Contains(t, tc.next, fields[tc.field])
			t.Logf("persisted %s = %v", tc.field, fields[tc.field])
			require.ElementsMatch(t, []int{0, 409}, codes)
			winner := 0
			if codes[1] == 0 {
				winner = 1
			}
			require.Equal(t, tc.next[winner], fields[tc.field])
			before := raw(t, id)
			api.post(t, first, route, request(1-winner), 409, nil)
			require.Equal(t, before, raw(t, id))
		})
	}

	t.Run("independent_fields", func(t *testing.T) {
		id := seed(t, false)
		codes := concurrent(t,
			bson.M{"targetId": id, "memo": "after", "expected": bson.M{"memo": "before"}},
			bson.M{"targetId": id, "colorTag": "red", "expected": bson.M{"colorTag": "blue"}})
		require.Equal(t, []int{0, 0}, codes)
		got := load(t, id)
		require.Equal(t, "after", got.Memo)
		require.Equal(t, "red", got.ColorTag)
		require.Equal(t, []string{"one", "two"}, got.Labels)

		// A conflict on one submitted field must reject the entire request.
		before := raw(t, id)
		api.post(t, second, route, bson.M{
			"targetId": id, "labels": []string{}, "memo": "stale",
			"expected": bson.M{"labels": []string{"one", "two"}, "memo": "before"},
		}, 409, nil)
		require.Equal(t, before, raw(t, id))
	})

	t.Run("label_order_and_membership", func(t *testing.T) {
		id := seed(t, false)
		before := raw(t, id)
		for _, labels := range [][]string{{"two", "one"}, {"one"}, {"one", "two", "three"}} {
			api.post(t, second, route, bson.M{
				"targetId": id, "labels": []string{"edited"}, "expected": bson.M{"labels": labels},
			}, 409, nil)
			require.Equal(t, before, raw(t, id))
		}
	})

	t.Run("legacy_literals_and_clear", func(t *testing.T) {
		id := seed(t, true)
		empty := bson.M{"labels": []string{}, "memo": "", "colorTag": ""}
		literal := bson.M{"labels": []string{"$memo", "plain"}, "memo": "$labels", "colorTag": "$memo"}
		update := func(values, expected bson.M) {
			t.Helper()
			api.post(t, first, route, bson.M{
				"targetId": id, "labels": values["labels"], "memo": values["memo"], "colorTag": values["colorTag"],
				"expected": expected,
			}, 0, nil)
			got := load(t, id)
			require.Equal(t, values["labels"], got.Labels)
			require.Equal(t, values["memo"], got.Memo)
			require.Equal(t, values["colorTag"], got.ColorTag)
			require.Zero(t, got.RegistrationRevision)
		}
		update(literal, empty)
		update(empty, literal)
		update(literal, empty)
		id = seed(t, true)
		_, err := targets.UpdateByID(t.Context(), id, bson.M{"$set": bson.M{"labels": nil, "memo": nil, "color_tag": nil}})
		require.NoError(t, err)
		update(literal, empty)
	})

	t.Run("missing_target", func(t *testing.T) {
		id := "domain:removed.invalid"
		api.post(t, first, route, bson.M{"targetId": id, "memo": "new", "expected": bson.M{"memo": ""}}, 409, nil)
		n, err := targets.CountDocuments(t.Context(), bson.M{"_id": id})
		require.NoError(t, err)
		require.Zero(t, n)
	})

	t.Run("registration_and_permissions", func(t *testing.T) {
		id := seed(t, false)
		reg := bson.M{"targetId": id, "registrationRevision": 0,
			"registration": bson.M{"assetAffiliation": "$memo", "responsiblePerson": "李四"}}
		note := bson.M{"targetId": id, "memo": "after", "expected": bson.M{"memo": "before"}}
		before := raw(t, id)
		for _, form := range []bson.M{reg, note} {
			api.check(t, "", http.MethodPost, path, form, 401, 401, nil)
			require.Equal(t, before, raw(t, id))
			api.check(t, reader, http.MethodPost, path, form, 403, 403, nil)
			require.Equal(t, before, raw(t, id))
		}
		require.Equal(t, []int{0, 0}, concurrent(t, reg, note))
		got := load(t, id)
		require.Equal(t, "after", got.Memo)
		require.Equal(t, "blue", got.ColorTag)
		require.Equal(t, []string{"one", "two"}, got.Labels)
		require.EqualValues(t, 1, got.RegistrationRevision)
		require.Equal(t, &model.InventoryRegistration{AssetAffiliation: "$memo", ResponsiblePerson: "李四"}, got.Registration)
		saved := raw(t, id)
		require.Equal(t, "internal", saved.Lookup("registration", "network").StringValue())
		history, err := saved.Lookup("registration_history").Array().Values()
		require.NoError(t, err)
		require.Len(t, history, 1)
		require.Equal(t, manager.Id.Hex(), history[0].Document().Lookup("actor_id").StringValue())
		api.post(t, first, route, reg, 409, nil)
		require.Equal(t, saved, raw(t, id))
		api.post(t, second, route, bson.M{"targetId": id, "memo": "", "expected": bson.M{"memo": "after"}}, 0, nil)
		updated := raw(t, id)
		require.Equal(t, "", updated.Lookup("memo").StringValue())
		for _, key := range []string{"registration", "registration_revision", "registration_history"} {
			require.Equal(t, saved.Lookup(key), updated.Lookup(key), key)
		}
	})

	// Preserve duplicate keys in the raw JSON, including nested expected values.
	for _, tc := range []struct{ name, fields string }{
		{"missing_expected", `"memo":"new"`},
		{"empty_expected", `"memo":"new","expected":{}`},
		{"expected_only", `"expected":{"memo":"before"}`},
		{"missing_original", `"memo":"new","colorTag":"red","expected":{"memo":"before"}`},
		{"extra_original", `"memo":"new","expected":{"memo":"before","colorTag":"blue"}`},
		{"wrong_field", `"memo":"new","expected":{"colorTag":"blue"}`},
		{"null_expected", `"memo":"new","expected":null`},
		{"null_original", `"memo":"new","expected":{"memo":null}`},
		{"null_new_value", `"memo":null,"expected":{"memo":"before"}`},
		{"wrong_labels_type", `"labels":["new"],"expected":{"labels":"one"}`},
		{"invalid_label", `"labels":[null],"expected":{"labels":["one","two"]}`},
		{"duplicate_field", `"memo":"x","memo":"new","expected":{"memo":"before"}`},
		{"duplicate_expected", `"memo":"new","expected":{"memo":"x"},"expected":{"memo":"before"}`},
		{"duplicate_original", `"memo":"new","expected":{"memo":"x","memo":"before"}`},
		{"unknown_field", `"memo":"new","color_tag":"red","expected":{"memo":"before"}`},
		{"registration_with_expected", `"registrationRevision":0,"registration":{},"expected":{"memo":"before"}`},
		{"registration_with_details", `"registrationRevision":0,"registration":{},"memo":"new","expected":{"memo":"before"}`},
		{"revision_with_details", `"registrationRevision":0,"memo":"new","expected":{"memo":"before"}`},
	} {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			id := seed(t, false)
			before := raw(t, id)
			body := json.RawMessage(`{"targetId":"` + id + `",` + tc.fields + `}`)
			api.post(t, first, route, body, xerr.ParamError, nil)
			require.Equal(t, before, raw(t, id))
		})
	}
}
