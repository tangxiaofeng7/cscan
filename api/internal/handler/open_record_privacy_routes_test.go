package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/logic"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRegisteredOpenRecordPrivacyMongo(t *testing.T) {
	api := newManagementAPI(t)
	ctx := t.Context()
	require.NoError(t, api.s.RoleModel.Insert(ctx, &model.Role{Name: "open-limited", MenuPaths: []string{}}))
	_, limited := api.account(t, "open-limited-user", "open-limited")
	_, admin := api.account(t, "open-record-owner", model.RoleSuperadmin)
	var org model.Organization
	require.NoError(t, api.s.MongoDB.Collection("organization").FindOne(ctx, bson.M{"name": "One"}).Decode(&org))
	issue := func(name, scope string, bounded bool) string {
		t.Helper()
		req := types.UserTokenCreateReq{
			Kind: "api", Name: name, Scopes: []string{scope}, ResourceMode: "account", ExpiresType: "permanent",
		}
		if bounded {
			req.ResourceMode, req.OrgIDs = "organizations", []string{org.Id.Hex()}
		}
		var preview logic.TokenPreview
		api.post(t, admin, "user/token/preview", req, 0, &preview)
		for _, route := range []string{"GET /api/open/v1/vulns", "GET /api/open/v1/vulns/:id"} {
			if bounded || scope != "readonly:read" {
				require.NotContains(t, preview.Routes, route)
			} else {
				require.Contains(t, preview.Routes, route)
			}
		}
		req.ReviewedRoutes = preview.Routes
		var issued types.UserTokenCreateResp
		api.post(t, admin, "user/token/issue", req, 0, &issued)
		require.NotEmpty(t, issued.Token)
		return issued.Token
	}
	reader := issue("open-records", "readonly:read", false)
	otherScope := issue("other-scope", "asset:read", false)
	orgOnly := issue("org-only", "readonly:read", true)

	const private = "private-open-record-"
	const label = "Stored note"
	const publicRef = "https://reference.invalid/note"
	id := primitive.NewObjectID()
	coll := api.s.MongoDB.Collection("vul")
	_, err := coll.InsertOne(ctx, bson.M{
		"_id": id, "vul_name": label, "severity": "info", "remediation": "Review note",
		"url":        "https://record.invalid/note?apiKey=" + private + "url",
		"references": bson.A{publicRef, publicRef + "?apiKey=" + private + "reference"},
		"request":    private + "request", "response": private + "response", "curl_command": private + "command",
		"matcher_name": private + "matcher", "extracted_results": bson.A{private + "extracted"},
		"pocfile": private + "file", "result": private + "result", "extra": private + "extra",
	})
	require.NoError(t, err)
	snapshot := func() bson.Raw {
		t.Helper()
		doc, err := coll.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		return doc
	}
	before := snapshot()
	check := func(route, recordID, token string, status, code int) {
		t.Helper()
		path := "/api/open/v1/" + strings.Replace(route, ":id", recordID, 1)
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		api.app.Serve(w, req)
		require.Equal(t, status, w.Code)
		require.Contains(t, w.Result().Header.Get("Cache-Control"), "no-store")
		raw := w.Body.Bytes()
		for _, value := range []string{private, reader, orgOnly, otherScope, limited, admin} {
			require.False(t, bytes.Contains(raw, []byte(value)), "private value returned")
		}
		var reply struct {
			Code *int
			Data map[string]any
		}
		require.NoError(t, json.Unmarshal(raw, &reply))
		require.NotNil(t, reply.Code)
		require.Equal(t, code, *reply.Code)
		if code != 0 {
			require.Empty(t, reply.Data)
			require.False(t, bytes.Contains(raw, []byte(id.Hex())))
			require.False(t, bytes.Contains(raw, []byte(label)))
		} else {
			row := reply.Data
			if route == "vulns" {
				require.EqualValues(t, 1, row["total"])
				items, ok := row["items"].([]any)
				require.True(t, ok)
				require.Len(t, items, 1)
				row, ok = items[0].(map[string]any)
				require.True(t, ok)
			}
			require.Equal(t, id.Hex(), row["id"])
			require.Equal(t, label, row["vulName"])
			require.Equal(t, "Review note", row["remediation"])
			require.Contains(t, row["references"], publicRef)
			for _, key := range []string{"request", "response", "curlCommand", "matcherName", "extractedResults", "pocFile", "extra", "result", "evidence"} {
				require.NotContains(t, row, key)
			}
		}
		require.True(t, bytes.Equal(before, snapshot()), "read modified the stored record")
		t.Logf("GET /api/open/v1/%s http=%d business=%d", route, status, code)
	}
	for _, route := range []string{"vulns", "vulns/:id"} {
		check(route, id.Hex(), "", 401, 401)
		check(route, id.Hex(), limited, 403, 403)
		check(route, id.Hex(), otherScope, 403, 403)
		check(route, id.Hex(), orgOnly, 403, 403)
		check(route, id.Hex(), reader, 200, 0)
		check(route, id.Hex(), admin, 200, 0)
	}
	// The Open API uses 400 for both malformed and absent records.
	check("vulns/:id", private+"invalid", reader, 400, 400)
	check("vulns/:id", primitive.NewObjectID().Hex(), reader, 400, 400)
}
