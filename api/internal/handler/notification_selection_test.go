package handler

import (
	"net/http"
	"reflect"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestNotificationWriteSelectionMongo(t *testing.T) {
	a := newManagementAPI(t)
	a.s.NotifyConfigModel = model.NewNotifyConfigStore(a.s.MongoDB, "fixture-notice-store")
	require.NoError(t, a.s.RoleModel.Insert(t.Context(), &model.Role{Name: model.RoleUser, MenuPaths: []string{"/dashboard"}}))
	_, admin := a.account(t, "notice-manager", model.RoleSuperadmin)
	_, member := a.account(t, "notice-member", model.RoleUser)
	seed := func(t *testing.T) *model.NotifyConfig {
		t.Helper()
		row := &model.NotifyConfig{Name: "Draft", Provider: "smtp", Status: model.StatusDisable, Config: "{}"}
		require.NoError(t, a.s.NotifyConfigModel.Insert(t.Context(), row))
		return row
	}
	other := seed(t)
	snapshot := func(t *testing.T) map[string][]bson.Raw {
		t.Helper()
		result := make(map[string][]bson.Raw)
		for _, name := range []string{"notify_config", "system_config"} {
			cur, err := a.s.MongoDB.Collection(name).Find(t.Context(), bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
			require.NoError(t, err)
			var rows []bson.Raw
			require.NoError(t, cur.All(t.Context(), &rows))
			result[name] = rows
		}
		return result
	}

	for _, path := range []string{"config/save", "config/delete", "config/test", "highrisk/config/save"} {
		for _, tc := range []struct {
			name, token  string
			status, code int
		}{
			{"anonymous", "", 401, 401},
			{"forbidden", member, 403, 403},
			{"query", admin, 200, 400},
			{"empty query", admin, 200, 400},
			{"malformed query", admin, 200, 400},
			{"extra selector", admin, 200, 400},
			{"unknown field", admin, 200, 400},
			{"unknown nested switch", admin, 200, 400},
			{"valid", admin, 200, 0},
		} {
			if tc.name == "unknown nested switch" && path != "config/save" {
				continue
			}
			t.Run(path+"/"+tc.name, func(t *testing.T) {
				selected := seed(t)
				body := bson.M{"id": selected.Id.Hex(), "revision": selected.EditRevision()}
				switch path {
				case "config/save":
					body["name"], body["status"], body["provider"] = "Edited", model.StatusDisable, selected.Provider
					body["config"], body["clearSecrets"] = "{}", nil
					if tc.name == "unknown nested switch" || tc.name == "valid" {
						filter := bson.M{
							"enabled": false, "highRiskFingerprints": []string{}, "highRiskPorts": []any{443, "8443"},
							"highRiskPocSeverities": []string{}, "newAssetNotify": false, "newRiskNotify": nil,
						}
						if tc.name == "valid" {
							filter["fixedNotify"] = false
						} else {
							filter["fixedNotfy"] = false
						}
						body["highRiskFilter"] = filter
					}
				case "config/test":
					// An empty config guarantees a business refusal before any delivery.
					body["provider"], body["config"], body["clearSecrets"] = "inert", "", nil
				case "highrisk/config/save":
					postNotificationAdmin(t, a, admin, path, types.HighRiskFilterConfigSaveReq{Enabled: true}, 0, nil)
					body = bson.M{"enabled": false, "highRiskPorts": []any{443, "8443"}, "fixedNotify": nil}
				}
				query := ""
				switch tc.name {
				case "anonymous", "forbidden", "query":
					query = "?id=" + other.Id.Hex()
				case "empty query":
					query = "?"
				case "malformed query":
					query = "?id=%"
				case "extra selector":
					body["ids"] = []string{other.Id.Hex()}
				case "unknown field":
					body["fixedNotfy"] = false
				}

				if tc.code != 0 || path == "config/test" {
					before := snapshot(t)
					defer func() {
						require.True(t, reflect.DeepEqual(before, snapshot(t)), "unexpected notification storage change")
					}()
				}
				if tc.code != 0 {
					a.check(t, tc.token, http.MethodPost, "/api/v1/notify/"+path+query, body, tc.status, tc.code, nil)
					return
				}
				if path == "config/test" {
					postNotificationAdmin(t, a, admin, path, body, 400, nil)
					return
				}
				postNotificationAdmin(t, a, admin, path, body, 0, nil)
				if path == "config/save" {
					saved, err := a.s.NotifyConfigModel.FindById(t.Context(), selected.Id.Hex())
					require.NoError(t, err)
					require.NotNil(t, saved)
					require.NotNil(t, saved.HighRiskFilter)
					require.Equal(t, []int{443, 8443}, saved.HighRiskFilter.HighRiskPorts)
					require.Nil(t, saved.HighRiskFilter.NewRiskNotify)
					require.Equal(t, new(false), saved.HighRiskFilter.FixedNotify)
				}
			})
		}
	}
}
