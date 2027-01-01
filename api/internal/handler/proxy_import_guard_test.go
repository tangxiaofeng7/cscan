package handler

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"cscan/api/internal/logic"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestRegisteredProxyImportGuardMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	owner, admin := a.account(t, "import-owner", model.RoleSuperadmin)
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{
		Name: "no-import", MenuPaths: []string{"/dashboard"}, IsSuperadmin: true,
	}))
	_, limited := a.account(t, "import-limited", "no-import")
	pat, err := model.GeneratePAT()
	require.NoError(t, err)
	require.NoError(t, a.s.UserTokenModel.Insert(ctx, &model.UserToken{
		UserId: owner.Id, SessionVersion: owner.SessionVersion, Name: "legacy wildcard",
		TokenHash: model.HashPAT(pat), Scopes: []string{"*"},
	}))

	// 仅登记、强制停用的历史占位记录。输入只含注释或已有条目，不创建节点或发起连接。
	const path = "/api/v1/proxy/import"
	const submitted, stored = "private-import-submission", "private-import-storage"
	const revision = int64(7)
	ciphertext := []byte(stored + "-ciphertext")
	archive := model.ProxyNode{
		ID: primitive.NewObjectID().Hex(), Protocol: "socks4", Host: "record.invalid", Port: 1,
		Name: "Archive", Remark: "token=" + stored, Enabled: false,
	}
	legacy := archive
	legacy.ID, legacy.Name, legacy.Username = primitive.NewObjectID().Hex(), "Legacy", "token="+submitted
	legacy.Ciphertext, legacy.PasswordVersion = ciphertext, 1
	coll := a.s.MongoDB.Collection("proxy_config")
	id := primitive.ObjectID{11: 1}
	_, err = coll.InsertOne(ctx, bson.M{
		"_id": id, "revision": revision, "scan_route": nil, "history": bson.A{},
		"nodes": []model.ProxyNode{archive, legacy},
	})
	require.NoError(t, err)
	snapshot := func(t *testing.T) bson.Raw {
		t.Helper()
		doc, err := coll.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		return doc
	}
	private := func(t *testing.T, raw []byte) {
		t.Helper()
		for _, marker := range []string{submitted, stored, base64.StdEncoding.EncodeToString(ciphertext)} {
			require.False(t, bytes.Contains(raw, []byte(marker)), "private import value was exposed")
		}
	}
	check := func(t *testing.T, token, query, body string, status, code int, invalidLine bool) {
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
		private(t, w.Body.Bytes())
		var reply struct {
			Code *int
			Data *logic.ProxyImportResult
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
		require.NotNil(t, reply.Code)
		require.Equal(t, code, *reply.Code)
		if code != 0 {
			require.Nil(t, reply.Data)
			require.False(t, bytes.Contains(w.Body.Bytes(), []byte(archive.ID)))
		} else {
			require.NotNil(t, reply.Data)
			require.Zero(t, reply.Data.Imported)
			require.Zero(t, reply.Data.Updated)
			require.Zero(t, reply.Data.Existed)
			require.Equal(t, revision, reply.Data.Config.Revision)
			require.Len(t, reply.Data.Config.Nodes, 2)
			require.False(t, reply.Data.Config.Nodes[0].Enabled)
			require.False(t, reply.Data.Config.Nodes[1].Enabled)
			require.True(t, reply.Data.Config.Nodes[1].HasPassword)
			if invalidLine {
				require.Equal(t, 1, reply.Data.Invalid)
				require.Equal(t, []model.ProxyLineIssue{{Line: 1, Reason: "invalidCredentials"}}, reply.Data.InvalidLines)
			} else {
				require.Zero(t, reply.Data.Invalid)
				require.Empty(t, reply.Data.InvalidLines)
			}
		}
		after := snapshot(t)
		if !invalidLine {
			require.True(t, bytes.Equal(before, after), "denial or comment changed stored BSON")
		} else {
			// 只允许追加一条无输入详情的拒绝审计，未知字段和凭据也必须原样保留。
			fields, err := before.Elements()
			require.NoError(t, err)
			current, err := after.Elements()
			require.NoError(t, err)
			require.Len(t, current, len(fields))
			for _, field := range fields {
				if field.Key() != "history" {
					old, now := field.Value(), after.Lookup(field.Key())
					require.Equal(t, old.Type, now.Type)
					require.True(t, bytes.Equal(old.Value, now.Value), "stored %s changed", field.Key())
				}
			}
			private(t, after.Lookup("history").Value)
			var previous, events []model.ProxyHistoryEvent
			require.NoError(t, before.Lookup("history").Unmarshal(&previous))
			require.NoError(t, after.Lookup("history").Unmarshal(&events))
			require.Len(t, events, len(previous)+1)
			require.Equal(t, previous, events[:len(previous)])
			last := events[len(previous)]
			require.Equal(t, owner.Id.Hex(), last.ActorID)
			require.Equal(t, revision, last.Revision)
			require.Equal(t, model.ProxyOutcomeInvalid, last.Outcome)
			require.Empty(t, last.Changes)
		}
		t.Logf("POST /api/v1/proxy/import http=%d business=%d", w.Code, *reply.Code)
	}

	const comment = `{"revision":7,"content":"# private-import-submission"}`
	check(t, "", "", comment, 401, 401, false)
	check(t, limited, "", comment, 403, 403, false)
	check(t, pat, "", comment, 403, 403, false)
	check(t, admin, "", comment, 200, 0, false)
	for _, tc := range []struct {
		name, query, body string
	}{
		{"query", "?token=" + submitted, comment},
		{"unknown field", "", `{"revision":7,"content":"#","private-import-submission":true}`},
		{"revision alias", "", `{"Revision":7,"content":"#"}`},
		{"content alias", "", `{"revision":7,"Content":"#"}`},
		{"duplicate revision", "", `{"revision":6,"revision":7,"content":"#"}`},
		{"duplicate content", "", `{"revision":7,"content":"# private-import-submission","content":"#"}`},
		{"escaped duplicate", "", `{"revision":7,"content":"#","\u0063ontent":"#"}`},
		{"null override", "", `{"revision":7,"content":"#","content":null}`},
		{"null content", "", `{"revision":7,"content":null}`},
		{"null revision", "", `{"revision":null,"content":"#"}`},
		{"wrong type", "", `{"revision":"7","content":"#"}`},
		{"trailing object", "", comment + " {}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check(t, admin, tc.query, tc.body, 400, 400, false)
		})
	}
	for _, tc := range []struct {
		name, username, label string
	}{
		{"private username", legacy.Username, ""},
		{"private name", "", "token=" + submitted},
		{"redacted name", "", "[redacted] " + archive.ID},
		{"masked name", "", "****"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entry := url.URL{Scheme: archive.Protocol, Host: "record.invalid:1", Fragment: tc.label}
			if tc.username != "" {
				entry.User = url.User(tc.username)
			}
			body, err := json.Marshal(bson.M{"revision": revision, "content": entry.String()})
			require.NoError(t, err)
			check(t, admin, "", string(body), 200, 0, true)
		})
	}
	log, err := a.s.MongoDB.Collection("proxy_request_log").FindOne(ctx, bson.M{"_id": "admin"}).Raw()
	require.NoError(t, err)
	private(t, log)
}
