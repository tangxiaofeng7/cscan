package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
)

func TestImportReceiptPrivacyMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: "receipt-reader", MenuPaths: []string{"/space-engine/online-search"}}))
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: "receipt-other", MenuPaths: []string{"/dashboard"}}))
	owner, session := a.account(t, "receipt-owner", "receipt-reader")
	_, foreign := a.account(t, "receipt-admin", model.RoleSuperadmin)
	_, denied := a.account(t, "receipt-other", "receipt-other")

	// Only synthesize terminal receipts. No import handler, provider or asset store is involved.
	asOwner := context.WithValue(ctx, middleware.UserIdKey, owner.Id.Hex())
	seed := func(platform, kind, diagnostic string) string {
		t.Helper()
		state := logic.SubmitImportTask(asOwner, platform, kind, 0)
		require.NotNil(t, state)
		state.Run(func() (int, string, error) {
			if diagnostic != "" {
				return 500, diagnostic, nil
			}
			return 0, "", nil
		})
		return state.TaskId
	}
	t.Run("token identity", func(t *testing.T) {
		require.Nil(t, logic.SubmitImportTask(ctx, "hunter", "current", 0))
		token := context.WithValue(asOwner, middleware.TokenIdKey, "fixture-one")
		state := logic.SubmitImportTask(token, "hunter", "current", 0)
		require.NotNil(t, state)
		state.Run(func() (int, string, error) { return 500, "保存失败", nil })
		for _, tc := range []struct {
			ctx  context.Context
			code int
		}{
			{ctx, 401}, {asOwner, 404}, {context.WithValue(asOwner, middleware.TokenIdKey, "fixture-two"), 404},
			{context.WithValue(token, middleware.UserIdKey, "other"), 404}, {token, 0},
		} {
			got, err := logic.NewOnlineAPILogic(tc.ctx, a.s).GetImportTaskResult(&types.OnlineImportTaskResultReq{TaskId: state.TaskId})
			require.NoError(t, err)
			require.Equal(t, tc.code, got.Code)
			if tc.code == 0 {
				require.Equal(t, "保存失败", got.ErrorMsg)
			} else {
				require.Empty(t, got.ErrorMsg)
				require.Empty(t, got.TaskId)
			}
		}
	})
	id := seed("hunter", "current", "")
	private := seed("token=private-fixture-platform", "token=private-fixture-type", "token=private-fixture-error")
	controls := seed("private-fixture\nname", "private-fixture\ttype", "private-fixture\rdiagnostic")
	body := func(value string) string { return `{"taskId":"` + value + `"}` }

	for _, route := range []string{"progress", "result"} {
		t.Run(route, func(t *testing.T) {
			path := "/api/v1/onlineapi/import/" + route
			read := func(t *testing.T, token, query, input string, status, code int) (types.OnlineImportTaskResultResp, string) {
				t.Helper()
				req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, path+query, strings.NewReader(input))
				req.Header.Set("Content-Type", "application/json")
				if token != "" {
					req.Header.Set("Authorization", "Bearer "+token)
				}
				w := httptest.NewRecorder()
				a.app.Serve(w, req)
				require.Equal(t, status, w.Code)
				require.Contains(t, w.Header().Get("Cache-Control"), "no-store")
				raw := w.Body.String()
				require.NotContains(t, raw, "private-fixture")
				require.NotContains(t, raw, owner.Id.Hex())
				var reply types.OnlineImportTaskResultResp
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
				require.Equal(t, code, reply.Code)
				for _, value := range []string{reply.Platform, reply.ImportType, reply.ErrorMsg, reply.Msg} {
					require.Equal(t, -1, strings.IndexFunc(value, unicode.IsControl))
				}
				if code != 0 {
					require.NotEmpty(t, reply.Msg)
					require.Equal(t, types.OnlineImportTaskResultResp{Code: code, Msg: reply.Msg}, reply)
				}
				t.Logf("POST %s http=%d business=%d", path, w.Code, reply.Code)
				return reply, raw
			}

			t.Run("authentication and menu", func(t *testing.T) {
				read(t, "", "", body(id), 401, 401)
				read(t, denied, "", body(id), 403, 403)
			})
			t.Run("owner", func(t *testing.T) {
				own, _ := read(t, session, "", body(id), 200, 0)
				require.Equal(t, id, own.TaskId)
				require.Equal(t, "completed", own.Status)
				require.Equal(t, "hunter", own.Platform)
				require.Equal(t, "current", own.ImportType)
				require.NotEmpty(t, own.StartTime)
				require.NotEmpty(t, own.EndTime)
			})

			const missing = "cdae0368-38e5-494e-8563-2f7b04457a1a"
			t.Run("foreign superadmin", func(t *testing.T) {
				_, absent := read(t, foreign, "", body(missing), 200, 404)
				_, hidden := read(t, foreign, "", body(id), 200, 404)
				require.JSONEq(t, absent, hidden)
			})
			for _, tc := range []struct{ name, id string }{{"credentials", private}, {"controls", controls}} {
				t.Run(tc.name, func(t *testing.T) {
					failed, _ := read(t, session, "", body(tc.id), 200, 0)
					require.Equal(t, tc.id, failed.TaskId)
					require.Equal(t, "failed", failed.Status)
				})
			}

			for _, tc := range []struct{ name, query, input string }{
				{"missing ID", "", "{}"},
				{"blank ID", "", body("  ")},
				{"invalid ID", "", body("private-fixture")},
				{"wrong type", "", `{"taskId":true}`},
				{"truncated JSON", "", `{"taskId":"private-fixture",`},
				{"unknown field", "", `{"taskId":"` + id + `","owner":"private-fixture"}`},
				{"duplicate ID", "", `{"taskId":"` + missing + `","taskId":"` + id + `"}`},
				{"escaped duplicate", "", `{"taskId":"` + id + `","task\u0049d":"` + missing + `"}`},
				{"trailing JSON", "", body(id) + body(missing)},
				{"query", "?taskId=private-fixture", body(id)},
				{"empty query", "?", body(id)},
				{"malformed query", "?taskId=%", body(id)},
			} {
				t.Run(tc.name, func(t *testing.T) {
					read(t, session, tc.query, tc.input, 200, 400)
				})
			}
		})
	}
}
