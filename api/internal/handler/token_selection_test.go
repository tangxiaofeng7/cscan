package handler

import (
	"maps"
	"net/http"
	"reflect"
	"testing"

	"cscan/api/internal/logic"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredTokenSelectionMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, session := a.account(t, "token-reviewer", model.RoleSuperadmin)
	tokens := a.s.UserTokenModel.Collection()
	snapshot := func(t *testing.T) []bson.Raw {
		t.Helper()
		cur, err := tokens.Find(t.Context(), bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var rows []bson.Raw
		require.NoError(t, cur.All(t.Context(), &rows))
		return rows
	}

	// The legacy form can omit kind and expiresType. The API wizard may
	// omit expiresAt for a permanent grant and include nil optional fields.
	create := bson.M{"name": "Personal", "scopes": []string{"user:read"}, "expiresAt": 0}
	var personal types.UserTokenCreateResp
	a.post(t, session, "user/token/create", create, 0, &personal)
	require.NotEmpty(t, personal.Id)
	require.Equal(t, []string{"user:read"}, personal.Scopes)
	require.Zero(t, personal.ExpiresAt)
	var orgs types.OrganizationListResp
	a.post(t, session, "organization/list", struct{}{}, 0, &orgs)
	require.NotEmpty(t, orgs.List)
	grant := types.UserTokenCreateReq{
		Kind: "api", Name: "Directory", ResourceMode: "organizations", ExpiresType: "permanent",
		OrgIDs: []string{orgs.List[0].Id}, Scopes: []string{"organization:read"},
	}
	before := snapshot(t)
	var preview logic.TokenPreview
	a.post(t, session, "user/token/preview", grant, 0, &preview)
	require.True(t, reflect.DeepEqual(before, snapshot(t)), "preview changed stored credentials")
	require.Equal(t, []string{"POST /api/v1/organization/list"}, preview.Routes)
	grant.ReviewedRoutes = preview.Routes
	var restricted types.UserTokenCreateResp
	a.post(t, session, "user/token/issue", grant, 0, &restricted)
	require.NotEmpty(t, restricted.Token)
	require.Equal(t, grant.OrgIDs, restricted.OrgIDs)
	require.NotEqual(t, personal.Id, restricted.Id)

	change := types.UserTokenSetStatusReq{Id: personal.Id, Status: model.StatusDisable}
	a.post(t, session, "user/token/setStatus", change, 0, nil)
	status := func(id string) string {
		t.Helper()
		oid, err := primitive.ObjectIDFromHex(id)
		require.NoError(t, err)
		row, err := tokens.FindOne(t.Context(), bson.M{"_id": oid}).Raw()
		require.NoError(t, err)
		return row.Lookup("status").StringValue()
	}
	require.Equal(t, model.StatusDisable, status(personal.Id))
	require.Equal(t, model.StatusEnable, status(restricted.Id))
	change.Kind, change.Status = "api", model.StatusEnable
	a.post(t, session, "user/token/setStatus", change, 0, nil)
	require.Equal(t, model.StatusEnable, status(personal.Id))

	for _, action := range []string{"create", "preview", "issue", "setStatus"} {
		body := bson.M{
			"kind": grant.Kind, "name": grant.Name, "resourceMode": grant.ResourceMode,
			"orgIds": grant.OrgIDs, "scopes": grant.Scopes, "expiresType": grant.ExpiresType,
		}
		query := "?orgIds=" + primitive.NewObjectID().Hex()
		extra := "orgId"
		switch action {
		case "create":
			body = create
			query = "?scopes=organization%3Aread"
		case "issue":
			body["reviewedRoutes"] = preview.Routes
		case "setStatus":
			body = bson.M{"id": personal.Id, "status": model.StatusDisable, "kind": "api"}
			query = "?id=" + restricted.Id
			extra = "tokenId"
		}
		for _, tc := range []struct {
			name, caller, query string
			status, code        int
		}{
			{"anonymous", "", query, 401, 401},
			{"forbidden", restricted.Token, query, 403, 403},
			{"conflicting query", session, query, 200, 400},
			{"empty query", session, "?", 200, 400},
			{"extra selector", session, "", 200, 400},
		} {
			t.Run(action+"/"+tc.name, func(t *testing.T) {
				payload := maps.Clone(body)
				if tc.name == "extra selector" {
					payload[extra] = restricted.Id
				}
				before := snapshot(t)
				a.check(t, tc.caller, http.MethodPost, "/api/v1/user/token/"+action+tc.query, payload, tc.status, tc.code, nil)
				require.True(t, reflect.DeepEqual(before, snapshot(t)), "rejected request changed stored credentials")
			})
		}
	}

	t.Run("misspelled scopes cannot select the legacy default", func(t *testing.T) {
		before := snapshot(t)
		a.post(t, session, "user/token/create", bson.M{
			"name": "Review", "scope": []string{"user:read"}, "expiresAt": 0,
		}, 400, nil)
		require.True(t, reflect.DeepEqual(before, snapshot(t)), "invalid grant issued a credential")
	})
}
