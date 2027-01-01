package handler

import (
	"fmt"
	"testing"
	"time"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestOrganizationVisibilityRoutesMongo(t *testing.T) {
	for _, route := range []string{"asset/list", "asset/site/list", "asset/domain/list", "asset/app/list", "asset/port/list"} {
		t.Run(route, func(t *testing.T) {
			api := newManagementAPI(t)
			_, session := api.account(t, "inventory-viewer", model.RoleSuperadmin)
			ctx := t.Context()
			orgs, assets := api.s.MongoDB.Collection("organization"), api.s.MongoDB.Collection("asset")
			owner, other := primitive.NewObjectID(), primitive.NewObjectID()
			for id, name := range map[primitive.ObjectID]string{owner: "Original", other: "Unrelated"} {
				_, err := orgs.InsertOne(ctx, bson.M{"_id": id, "name": name, "status": model.StatusEnable})
				require.NoError(t, err)
			}

			// Separate hosts, ports and applications give each grouped row a
			// single source, including the record that has never had an owner.
			orgIDs := []string{owner.Hex(), other.Hex(), ""}
			ids := make([]primitive.ObjectID, len(orgIDs))
			for i, orgID := range orgIDs {
				ids[i] = primitive.NewObjectID()
				host, port := fmt.Sprintf("entry%d.invalid", i), 8000+i
				at := time.Unix(1700000000+int64(i), 0)
				doc := bson.M{
					"_id": ids[i], "host": host, "domain": host, "port": port,
					"authority": fmt.Sprintf("%s:%d", host, port), "is_http": true, "service": "https",
					"title": host, "app": bson.A{fmt.Sprintf("application%d", i)}, "source": "manual",
					"create_time": at, "update_time": at,
				}
				if orgID != "" {
					doc["org_id"] = orgID
				}
				_, err := assets.InsertOne(ctx, doc)
				require.NoError(t, err)
			}
			snapshot := func() []bson.Raw {
				t.Helper()
				var docs []bson.Raw
				for _, id := range ids {
					raw, err := assets.FindOne(ctx, bson.M{"_id": id}).Raw()
					require.NoError(t, err)
					docs = append(docs, raw)
				}
				return docs
			}
			before := snapshot()

			// The port view only names an organization on scoped requests.
			// Application and port aggregates do not expose a per-record ID.
			read := func(t *testing.T, scoped bool) []map[string]any {
				t.Helper()
				input := bson.M{"page": 1, "pageSize": 10}
				want := len(ids)
				if scoped {
					input["orgId"], want = owner.Hex(), 1
				}
				var page struct {
					Total int
					List  []map[string]any
				}
				api.post(t, session, route, input, 0, &page)
				require.Equal(t, want, page.Total)
				require.Len(t, page.List, want)
				rows := make([]map[string]any, want)
				for _, row := range page.List {
					for i := range rows {
						host := fmt.Sprintf("entry%d.invalid", i)
						switch route {
						case "asset/port/list":
							if row["port"] != float64(8000+i) {
								continue
							}
							require.Equal(t, []any{host}, row["hosts"])
						case "asset/app/list":
							if row["app"] != fmt.Sprintf("application%d", i) {
								continue
							}
							require.Equal(t, []any{host}, row["assets"])
						default:
							if row["id"] != ids[i].Hex() {
								continue
							}
							if orgIDs[i] == "" {
								require.Empty(t, row["orgId"])
							} else {
								require.Equal(t, orgIDs[i], row["orgId"])
							}
						}
						require.Nil(t, rows[i], "duplicate source row")
						rows[i] = row
					}
				}
				for _, row := range rows {
					require.NotNil(t, row, "missing source row")
				}
				return rows
			}
			check := func(t *testing.T, name string) []map[string]any {
				t.Helper()
				scoped, all := read(t, true), read(t, false)
				require.Empty(t, all[2]["orgName"])
				if route == "asset/port/list" {
					require.Empty(t, all[0]["orgName"])
					require.Empty(t, all[1]["orgName"])
				} else {
					require.Equal(t, "Unrelated", all[1]["orgName"])
					require.Equal(t, scoped[0], all[0])
				}
				if name == "" {
					require.Empty(t, scoped[0]["orgName"], "deleted organization should no longer have a display name")
				} else {
					require.Equal(t, name, scoped[0]["orgName"])
				}
				delete(scoped[0], "orgName")
				delete(all[0], "orgName")
				return append(all, scoped[0])
			}

			initial := check(t, "Original")
			// Simulate a writer outside this API instance. No local cache
			// invalidation, new login, forced refresh or expiry wait.
			changed, err := orgs.UpdateByID(ctx, owner, bson.M{"$set": bson.M{"name": "Renamed"}})
			require.NoError(t, err)
			require.EqualValues(t, 1, changed.ModifiedCount)
			t.Run("renamed", func(t *testing.T) {
				require.Equal(t, initial, check(t, "Renamed"))
			})
			removed, err := orgs.DeleteOne(ctx, bson.M{"_id": owner})
			require.NoError(t, err)
			require.EqualValues(t, 1, removed.DeletedCount)
			t.Run("deleted", func(t *testing.T) {
				require.Equal(t, initial, check(t, ""))
			})
			require.Equal(t, before, snapshot())
		})
	}
}

func TestOrganizationSharedGroupsMongo(t *testing.T) {
	api := newManagementAPI(t)
	_, session := api.account(t, "group-viewer", model.RoleSuperadmin)
	ctx := t.Context()
	orgs, assets := api.s.MongoDB.Collection("organization"), api.s.MongoDB.Collection("asset")
	first, second := primitive.NewObjectID(), primitive.NewObjectID()
	for id, name := range map[primitive.ObjectID]string{first: "First", second: "Second"} {
		_, err := orgs.InsertOne(ctx, bson.M{"_id": id, "name": name, "status": model.StatusEnable})
		require.NoError(t, err)
	}
	stored := map[primitive.ObjectID]string{}
	for i, owner := range []primitive.ObjectID{first, second, first, first} {
		group := "shared"
		if i >= 2 {
			group = "single"
		}
		id := primitive.NewObjectID()
		host := fmt.Sprintf("node%d.%s.invalid", i, group)
		_, err := assets.InsertOne(ctx, bson.M{
			"_id": id, "org_id": owner.Hex(), "host": host, "domain": group + ".invalid",
			"port": 443, "authority": host + ":443", "app": bson.A{group}, "source": "manual",
		})
		require.NoError(t, err)
		stored[id] = owner.Hex()
	}
	for _, tc := range []struct {
		name, orgID, orgName string
		hosts                []string
	}{
		{"shared", "", "", []string{"node0.shared.invalid", "node1.shared.invalid"}},
		{"first", first.Hex(), "First", []string{"node0.shared.invalid"}},
		{"second", second.Hex(), "Second", []string{"node1.shared.invalid"}},
	} {
		query := bson.M{"page": 1, "pageSize": 10, "orgId": tc.orgID}
		want := 2
		if tc.orgID == second.Hex() {
			want = 1
		}
		t.Run("domain/"+tc.name, func(t *testing.T) {
			var page types.DomainListResp
			api.post(t, session, "asset/domain/list", query, 0, &page)
			require.Equal(t, want, page.Total)
			byName := map[string]types.Domain{}
			for _, item := range page.List {
				byName[item.Domain] = item
			}
			require.Len(t, byName, want)
			require.Contains(t, byName, "shared.invalid")
			if want == 2 {
				require.Equal(t, "First", byName["single.invalid"].OrgName)
				require.Equal(t, first.Hex(), byName["single.invalid"].OrgId)
			}
			require.Equal(t, tc.orgName, byName["shared.invalid"].OrgName)
			require.Equal(t, tc.orgID, byName["shared.invalid"].OrgId)
		})
		t.Run("app/"+tc.name, func(t *testing.T) {
			var page types.AppListResp
			api.post(t, session, "asset/app/list", query, 0, &page)
			require.EqualValues(t, want, page.Total)
			byName := map[string]types.AppItem{}
			for _, item := range page.List {
				byName[item.App] = item
			}
			require.Len(t, byName, want)
			if want == 2 {
				require.Equal(t, "First", byName["single"].OrgName)
				require.ElementsMatch(t, []string{"node2.single.invalid", "node3.single.invalid"}, byName["single"].Assets)
			}
			require.ElementsMatch(t, tc.hosts, byName["shared"].Assets)
			require.Equal(t, tc.orgName, byName["shared"].OrgName)
		})
	}
	for id, owner := range stored {
		row, err := assets.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		require.Equal(t, owner, row.Lookup("org_id").StringValue())
	}
}
