package logic

import (
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"

	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestOrganizationListReadFailures(t *testing.T) {
	ctx, s := t.Context(), newTestSvcCtxDB(t)
	s.OrganizationModel = model.NewOrganizationModel(s.MongoDB)
	orgs := s.MongoDB.Collection("organization")
	id := primitive.NewObjectID()
	_, err := orgs.InsertOne(ctx, bson.M{"_id": id, "name": bson.M{"private": "unreadable"}})
	require.NoError(t, err)
	_, err = s.MongoDB.Collection("asset").InsertOne(ctx, bson.M{
		"host": "example.invalid", "domain": "example.invalid", "port": 80, "is_http": true,
		"org_id": id.Hex(), "app": bson.A{"Example"},
	})
	require.NoError(t, err)
	for name, read := range map[string]func() (any, error){
		"assets": func() (any, error) {
			return NewAssetListLogic(ctx, s).AssetList(&types.AssetListReq{})
		},
		"domains": func() (any, error) {
			return NewDomainLogic(ctx, s).DomainList(&types.DomainListReq{})
		},
		"sites": func() (any, error) {
			return NewSiteLogic(ctx, s).SiteList(&types.SiteListReq{})
		},
		"apps": func() (any, error) {
			return NewAppListLogic(ctx, s).AppList(&types.AppListReq{})
		},
		"ports": func() (any, error) {
			return NewPortListLogic(ctx, s).PortList(&types.PortListReq{OrgId: id.Hex()})
		},
	} {
		t.Run(name, func(t *testing.T) {
			for _, valid := range []bool{false, true} {
				value := bson.M{"name": bson.M{"private": "unreadable"}}
				if valid {
					// A display-name query does not depend on unrelated legacy fields.
					value = bson.M{"name": "Restored", "business_apps": 7}
				}
				_, err := orgs.UpdateByID(ctx, id, bson.M{"$set": value})
				require.NoError(t, err)
				resp, err := read()
				require.NoError(t, err)
				body, err := json.Marshal(resp)
				require.NoError(t, err)
				require.NotContains(t, string(body), "unreadable")
				var data struct {
					Code, Total int
					List        []struct{ OrgName string }
				}
				require.NoError(t, json.Unmarshal(body, &data))
				require.NotNil(t, data.List)
				if !valid {
					require.Equal(t, xerr.ServerError, data.Code)
					require.Zero(t, data.Total)
					require.Empty(t, data.List)
					continue
				}
				require.Zero(t, data.Code)
				require.Equal(t, 1, data.Total)
				require.Len(t, data.List, 1)
				require.Equal(t, "Restored", data.List[0].OrgName)
			}
		})
	}
}

func TestOrganizationGroupConsistency(t *testing.T) {
	ctx, s := t.Context(), newTestSvcCtxDB(t)
	s.OrganizationModel = model.NewOrganizationModel(s.MongoDB)
	owner, peer := primitive.NewObjectID(), primitive.NewObjectID()
	_, err := s.MongoDB.Collection("organization").InsertMany(ctx, []any{
		bson.M{"_id": owner, "name": "Owner"}, bson.M{"_id": peer, "name": "Peer"},
	})
	require.NoError(t, err)
	assets := s.MongoDB.Collection("asset")
	var docs []any
	for i := range 101 {
		docs = append(docs, bson.M{
			"host": fmt.Sprintf("item%d.example.invalid", i), "port": 80, "domain": "example.invalid",
			"org_id": owner.Hex(), "app": bson.A{"Example"}, "update_time": time.Unix(int64(i), 0),
		})
	}
	inserted, err := assets.InsertMany(ctx, docs)
	require.NoError(t, err)
	// The oldest member is outside the preview. Group ownership cannot be
	// inferred from its first row or from the displayed sample.
	check := func(t *testing.T, filter, wantID, wantName string) {
		t.Helper()
		domains, err := NewDomainLogic(ctx, s).DomainList(&types.DomainListReq{OrgId: filter})
		require.NoError(t, err)
		require.Zero(t, domains.Code)
		require.Len(t, domains.List, 1)
		require.Equal(t, wantID, domains.List[0].OrgId)
		require.Equal(t, wantName, domains.List[0].OrgName)
		apps, err := NewAppListLogic(ctx, s).AppList(&types.AppListReq{OrgId: filter})
		require.NoError(t, err)
		require.Zero(t, apps.Code)
		require.Len(t, apps.List, 1)
		require.Equal(t, wantName, apps.List[0].OrgName)
	}
	check(t, "", owner.Hex(), "Owner")
	for _, tc := range []struct {
		name   string
		update bson.M
	}{
		{"mixed", bson.M{"$set": bson.M{"org_id": peer.Hex()}}},
		{"null", bson.M{"$set": bson.M{"org_id": nil}}},
		{"missing", bson.M{"$unset": bson.M{"org_id": ""}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := assets.UpdateByID(ctx, inserted.InsertedIDs[0], tc.update)
			require.NoError(t, err)
			check(t, "", "", "")
			check(t, owner.Hex(), owner.Hex(), "Owner")
		})
	}
	t.Run("bounded pages", func(t *testing.T) {
		for _, risk := range []bool{false, true} {
			for _, size := range []int{0, -1, 101} {
				page, err := NewAssetListLogic(ctx, s).AssetList(&types.AssetListReq{PageSize: size, SortByRisk: risk})
				require.NoError(t, err)
				require.Zero(t, page.Code)
				require.Equal(t, 101, page.Total)
				if size <= 0 {
					require.Len(t, page.List, 20)
				} else {
					require.Len(t, page.List, 100)
				}
			}
			page, err := NewAssetListLogic(ctx, s).AssetList(&types.AssetListReq{Page: math.MaxInt, PageSize: 100, SortByRisk: risk})
			require.NoError(t, err)
			require.Zero(t, page.Code)
			require.Empty(t, page.List)
		}
	})
}
