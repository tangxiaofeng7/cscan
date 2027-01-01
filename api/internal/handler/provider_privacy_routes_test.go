package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type providerPrivacyFixture struct {
	api    managementAPI
	doc    model.SubfinderProvider
	before bson.Raw
}

// 每个临时库只有一条停用的虚构记录，不通过保存接口创建任何配置。
func newProviderPrivacyFixture(t *testing.T, keys []string) providerPrivacyFixture {
	t.Helper()
	a := newManagementAPI(t)
	at := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	doc := model.SubfinderProvider{
		Id: primitive.NewObjectID(), Provider: "fixture-provider", Status: model.StatusDisable,
		Keys: keys, Description: "stored-fixture-description", CreateTime: at, UpdateTime: at,
	}
	coll := a.s.MongoDB.Collection("subfinder_provider")
	_, err := coll.InsertOne(t.Context(), doc)
	require.NoError(t, err)
	before, err := coll.FindOne(t.Context(), bson.M{"_id": doc.Id}).Raw()
	require.NoError(t, err)
	return providerPrivacyFixture{api: a, doc: doc, before: before}
}

func (f providerPrivacyFixture) check(t *testing.T, token, path string, body any, status, code int) json.RawMessage {
	t.Helper()
	var raw json.RawMessage
	f.api.check(t, token, http.MethodPost, "/api/v1/subfinder/provider/"+path, body, status, code, &raw)
	for _, marker := range []string{"pZQ9", "fixture-private", "tYV4", "Qz7!", "模拟凭据", "fixture-submitted"} {
		require.False(t, bytes.Contains(raw, []byte(marker)), "credential fragment returned by %s", path)
	}
	if path != "list" || code != 0 {
		for _, marker := range []string{f.doc.Id.Hex(), f.doc.Provider, f.doc.Description} {
			require.False(t, bytes.Contains(raw, []byte(marker)), "stored metadata returned by %s", path)
		}
	}
	coll := f.api.s.MongoDB.Collection("subfinder_provider")
	count, err := coll.CountDocuments(t.Context(), bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 1, count, path)
	after, err := coll.FindOne(t.Context(), bson.M{"_id": f.doc.Id}).Raw()
	require.NoError(t, err)
	require.True(t, bytes.Equal(f.before, after), "stored provider changed after %s", path)
	route, _, _ := strings.Cut(path, "?")
	t.Logf("POST /api/v1/subfinder/provider/%s http=%d business=%d", route, status, code)
	return raw
}

func (f providerPrivacyFixture) revision(t *testing.T, token string) string {
	t.Helper()
	raw := f.check(t, token, "list", struct{}{}, 200, 0)
	var reply struct {
		List []struct {
			ID, Provider, Status, Description, Revision string
			Keys                                        []string
		}
	}
	require.NoError(t, json.Unmarshal(raw, &reply))
	require.True(t, len(reply.List) == 1)
	row := reply.List[0]
	require.Equal(t, f.doc.Id.Hex(), row.ID)
	require.Equal(t, f.doc.Provider, row.Provider)
	require.Equal(t, model.StatusDisable, row.Status)
	require.Equal(t, f.doc.Description, row.Description)
	require.True(t, len(row.Keys) == len(f.doc.Keys))
	for _, masked := range row.Keys {
		require.True(t, masked == "****", "provider key was not fully redacted")
	}
	require.NotEmpty(t, row.Revision)
	return row.Revision
}

func TestRegisteredProviderPrivacyMongo(t *testing.T) {
	f := newProviderPrivacyFixture(t, []string{"pZQ9-fixture-private-tYV4", "Qz7!", "模拟凭据", "fixture-private\nline", ""})
	const menu = "/settings-subfinder"
	for _, role := range []*model.Role{
		{Name: model.RoleAdmin, MenuPaths: []string{menu}},
		{Name: "provider-reader", MenuPaths: []string{menu}},
		{Name: "provider-limited", MenuPaths: []string{}, IsSuperadmin: true},
	} {
		require.NoError(t, f.api.s.RoleModel.Insert(t.Context(), role))
	}
	_, admin := f.api.account(t, "provider-admin", model.RoleAdmin)
	_, reader := f.api.account(t, "provider-reader", "provider-reader")
	_, limited := f.api.account(t, "provider-limited", "provider-limited")
	revision := f.revision(t, admin)
	require.True(t, revision == f.revision(t, reader), "reading an unchanged row altered its revision")
	for _, token := range []string{admin, reader} {
		raw := f.check(t, token, "info", struct{}{}, 200, 0)
		require.False(t, bytes.Contains(raw, []byte(revision)))
		var info struct{ List []map[string]json.RawMessage }
		require.NoError(t, json.Unmarshal(raw, &info))
		require.True(t, len(info.List) > 0)
		for _, item := range info.List {
			_, hasProvider := item["provider"]
			require.True(t, hasProvider)
			for _, name := range []string{"keys", "revision", "id", "status"} {
				_, present := item[name]
				require.False(t, present, "configuration field returned in public metadata")
			}
		}
	}

	save := func(keys []string, rev string) bson.M {
		body := bson.M{"provider": f.doc.Provider, "keys": keys, "status": model.StatusDisable, "description": "fixture-submitted"}
		if rev != "" {
			body["revision"] = rev
		}
		return body
	}
	replacement := []string{"fixture-submitted-key"}
	for _, path := range []string{"list", "info", "save"} {
		var body any = struct{}{}
		if path == "save" {
			body = save(replacement, revision)
			f.check(t, reader, path, body, 403, 403)
		}
		f.check(t, "", path, body, 401, 401)
		f.check(t, limited, path, body, 403, 403)
	}

	f.check(t, admin, "save?status=disable", save(replacement, revision), 200, 400)
	for _, tc := range []struct {
		name string
		body any
	}{
		{"duplicate", json.RawMessage(`{"provider":"fixture-provider","status":"disable","keys":["fixture-submitted"],"keys":[]}`)},
		{"alias", json.RawMessage(`{"provider":"fixture-provider","status":"disable","keys":[],"Keys":["fixture-submitted"]}`)},
		{"unknown", json.RawMessage(`{"provider":"fixture-provider","status":"disable","keys":[],"unexpected":true}`)},
		{"null", save(nil, revision)},
		{"full mask", save([]string{"****"}, revision)},
		{"legacy mask", save([]string{"pZQ9****tYV4"}, revision)},
		{"mixed masks", save([]string{"fixture-submitted-key", "fake****mask"}, revision)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f.check(t, admin, "save", tc.body, 200, 400)
		})
	}
	for _, rev := range []string{"", "stale"} {
		f.check(t, admin, "save", save(replacement, rev), 200, 409)
		f.check(t, admin, "save", save([]string{}, rev), 200, 409)
	}
}

func TestRegisteredProviderRejectsEnableWithoutKeysMongo(t *testing.T) {
	f := newProviderPrivacyFixture(t, []string{})
	_, admin := f.api.account(t, "provider-empty", model.RoleSuperadmin)
	f.check(t, admin, "save", bson.M{
		"provider": f.doc.Provider, "status": model.StatusEnable,
		"keys": []string{}, "revision": f.revision(t, admin),
	}, 200, 400)
}

func TestProviderDescriptionPrivacyMongo(t *testing.T) {
	f := newProviderPrivacyFixture(t, []string{"fixture-private"})
	_, admin := f.api.account(t, "description-owner", model.RoleSuperadmin)
	ctx := t.Context()
	coll := f.api.s.MongoDB.Collection("subfinder_provider")
	old := "old note with fixture-private in text"
	_, err := coll.UpdateOne(ctx, bson.M{"_id": f.doc.Id}, bson.M{"$set": bson.M{"description": old}})
	require.NoError(t, err)
	check := func() string {
		t.Helper()
		var doc model.SubfinderProvider
		require.NoError(t, coll.FindOne(ctx, bson.M{"_id": f.doc.Id}).Decode(&doc))
		require.True(t, doc.Description == old)
		var err error
		f.before, err = coll.FindOne(ctx, bson.M{"_id": f.doc.Id}).Raw()
		require.NoError(t, err)
		raw := f.check(t, admin, "list", struct{}{}, 200, 0)
		var page struct{ List []struct{ Revision string } }
		require.NoError(t, json.Unmarshal(raw, &page))
		require.Len(t, page.List, 1)
		require.NotEmpty(t, page.List[0].Revision)
		return page.List[0].Revision
	}
	rev := check()
	body := bson.M{"provider": f.doc.Provider, "keys": []string{"fixture-submitted"}, "status": model.StatusDisable, "revision": rev}
	for _, note := range []string{old, "copy fixture-submitted", "token=fixture-submitted"} {
		body["description"] = note
		f.check(t, admin, "save", body, 200, 400)
	}
	delete(body, "description")
	var receipt struct{ Revision string }
	f.api.post(t, admin, "subfinder/provider/save", body, 0, &receipt)
	require.NotEqual(t, rev, receipt.Revision)
	require.Equal(t, receipt.Revision, check())
	t.Log("POST /api/v1/subfinder/provider/save http=200 business=0")
}

func TestRegisteredProviderEditConflictMongo(t *testing.T) {
	f := newProviderPrivacyFixture(t, []string{"fixture-private"})
	_, admin := f.api.account(t, "provider-edit", model.RoleSuperadmin)
	ctx := t.Context()
	coll := f.api.s.MongoDB.Collection("subfinder_provider")
	initial := f.revision(t, admin)
	change := func(revision string, keys []string, code int) string {
		t.Helper()
		body := bson.M{"provider": f.doc.Provider, "keys": keys, "status": model.StatusDisable, "revision": revision}
		var raw json.RawMessage
		f.api.post(t, admin, "subfinder/provider/save", body, code, &raw)
		require.False(t, bytes.Contains(raw, []byte("fixture-")))
		var reply struct{ Revision string }
		require.NoError(t, json.Unmarshal(raw, &reply))
		if code == 0 {
			require.NotEmpty(t, reply.Revision)
			require.NotEqual(t, revision, reply.Revision)
		} else {
			require.Empty(t, reply.Revision)
		}
		t.Logf("POST /api/v1/subfinder/provider/save http=200 business=%d", code)
		return reply.Revision
	}
	read := func(key, revision string) bson.Raw {
		t.Helper()
		row, err := coll.FindOne(ctx, bson.M{"_id": f.doc.Id}).Raw()
		require.NoError(t, err)
		var doc model.SubfinderProvider
		require.NoError(t, bson.Unmarshal(row, &doc))
		require.Equal(t, f.doc.CreateTime, doc.CreateTime)
		require.Equal(t, f.doc.Description, doc.Description)
		require.Equal(t, model.StatusDisable, doc.Status)
		require.True(t, len(doc.Keys) == 1 && doc.Keys[0] == key)
		f.before = row
		require.Equal(t, revision, f.revision(t, admin))
		return row
	}
	second := change(initial, []string{}, 0)
	before := read("fixture-private", second)
	change(initial, []string{"fixture-submitted"}, 409)
	require.True(t, bytes.Equal(before, read("fixture-private", second)))
	third := change(second, []string{"fixture-submitted"}, 0)
	before = read("fixture-submitted", third)
	change(second, []string{}, 409)
	require.True(t, bytes.Equal(before, read("fixture-submitted", third)))
}
