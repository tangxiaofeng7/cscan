package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

func TestRegisteredTemplateExportPrivacyMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	a.s.ScanTemplateModel = model.NewScanTemplateModel(a.s.MongoDB)
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: "no-templates", MenuPaths: []string{"/dashboard"}}))
	_, limited := a.account(t, "template-limited", "no-templates")
	_, admin := a.account(t, "template-owner", model.RoleSuperadmin)

	// 直接预置无执行内容的元数据，所有请求只经过导出路由。
	const path = "/api/v1/task/template/export"
	const private = "private-template-fixture"
	coll := a.s.MongoDB.Collection("scan_template")
	insert := func(name string, description any, config string) string {
		t.Helper()
		id := primitive.NewObjectID()
		_, err := coll.InsertOne(ctx, bson.M{
			"_id": id, "name": name, "description": description, "category": "custom",
			"tags": []string{"note"}, "config": config, "use_count": 7,
		})
		require.NoError(t, err)
		return id.Hex()
	}
	first := insert("export-alpha", "first note", "{}")
	second := insert("export-beta", "second note", "{}")
	alpha := types.ScanTemplateExportItem{Name: "export-alpha", Description: "first note", Category: "custom", Tags: []string{"note"}, Config: "{}"}
	beta := types.ScanTemplateExportItem{Name: "export-beta", Description: "second note", Category: "custom", Tags: []string{"note"}, Config: "{}"}
	snapshot := func(t *testing.T) []bson.Raw {
		t.Helper()
		cur, err := coll.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		require.NoError(t, err)
		var docs []bson.Raw
		require.NoError(t, cur.All(ctx, &docs))
		return docs
	}
	selectIDs := func(ids ...string) string {
		t.Helper()
		raw, err := json.Marshal(bson.M{"ids": ids})
		require.NoError(t, err)
		return string(raw)
	}
	// 保留原始 JSON 字节，避免测试客户端提前合并重复键或拒绝尾随内容。
	check := func(t *testing.T, token, query, body string, status, code int, want ...types.ScanTemplateExportItem) {
		t.Helper()
		before := snapshot(t)
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path+query, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		a.app.Serve(w, r)
		require.Equal(t, status, w.Code)
		require.Contains(t, w.Result().Header.Get("Cache-Control"), "no-store")
		raw := w.Body.Bytes()
		require.False(t, bytes.Contains(raw, []byte(private)), "private data in export response")
		var reply struct {
			Code *int
			Data string
		}
		require.NoError(t, json.Unmarshal(raw, &reply))
		require.NotNil(t, reply.Code)
		require.Equal(t, code, *reply.Code)
		if code == 0 {
			var rows []types.ScanTemplateExportItem
			require.NoError(t, json.Unmarshal([]byte(reply.Data), &rows))
			if body == "{}" || body == `{"ids":[]}` {
				require.ElementsMatch(t, want, rows)
			} else {
				require.Equal(t, want, rows)
			}
		} else {
			require.Empty(t, reply.Data)
			for _, name := range []string{"export-alpha", "export-beta", "export-sensitive", "export-broken"} {
				require.False(t, bytes.Contains(raw, []byte(name)), "rejected export returned stored metadata")
			}
		}
		after := snapshot(t)
		require.Len(t, after, len(before))
		for i := range before {
			require.True(t, bytes.Equal(before[i], after[i]), "export changed stored BSON")
		}
		t.Logf("POST /api/v1/task/template/export http=%d business=%d", w.Code, *reply.Code)
	}

	check(t, "", "", "{}", 401, 401)
	check(t, limited, "", selectIDs(first), 403, 403)
	check(t, admin, "", selectIDs(second), 200, 0, beta)
	check(t, admin, "", selectIDs(first, second), 200, 0, alpha, beta)
	check(t, admin, "", selectIDs(second, first), 200, 0, beta, alpha)
	// 页面以空对象明确请求全部。空数组同义，空请求体不属于这两种形式。
	for _, all := range []string{"{}", `{"ids":[]}`} {
		check(t, admin, "", all, 200, 0, alpha, beta)
	}
	for _, tc := range []struct {
		name, query, body string
	}{
		{"empty body", "", ""},
		{"not an object", "", "[]"},
		{"null body", "", "null"},
		{"unknown selection", "", `{"id":"` + first + `"}`},
		{"alias", "", `{"Ids":[]}`},
		{"duplicate", "", `{"ids":["` + first + `"],"ids":[]}`},
		{"escaped duplicate", "", `{"ids":[],"i\u0064s":[]}`},
		{"null selection", "", `{"ids":null}`},
		{"null item", "", `{"ids":[null]}`},
		{"encoded array", "", `{"ids":"[]"}`},
		{"wrong item type", "", `{"ids":[42]}`},
		{"duplicate ID", "", selectIDs(first, first)},
		{"duplicate ID different case", "", selectIDs(first, strings.ToUpper(first))},
		{"blank ID", "", selectIDs("")},
		{"zero ID", "", selectIDs(primitive.NilObjectID.Hex())},
		{"invalid ID after valid", "", selectIDs(first, private)},
		{"query selection", "?ids=" + first, "{}"},
		{"unrelated query", "?note=" + private, selectIDs(second)},
		{"trailing object", "", selectIDs(first) + " {}"},
		{"trailing bytes", "", "{} " + private},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check(t, admin, tc.query, tc.body, 200, 400)
		})
	}
	missing := primitive.NewObjectID().Hex()
	check(t, admin, "", selectIDs(missing), 200, 404)
	check(t, admin, "", selectIDs(first, missing), 200, 404)

	sensitive := insert("export-sensitive", "legacy note", `{"token":"`+private+`"}`)
	for _, body := range []string{selectIDs(sensitive), selectIDs(first, sensitive), "{}", `{"ids":[]}`} {
		check(t, admin, "", body, 200, 403)
	}
	check(t, admin, "", selectIDs(first), 200, 0, alpha)

	// 第二条记录的描述无法解码为字符串，第一条也不应作为部分成功返回。
	broken := insert("export-broken", bson.M{"legacy": private}, "{}")
	check(t, admin, "", selectIDs(first, broken), 200, 500)
	check(t, admin, "", selectIDs(second), 200, 0, beta)
}
