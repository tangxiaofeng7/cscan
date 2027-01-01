package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFixtureSession(t *testing.T) {
	companies := "[]"
	var readErr error
	h := fixture("local-only", func(*http.Request) (string, error) { return companies, readErr })
	request := func(method, path, body, token string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "/api/"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		h.ServeHTTP(w, r)
		require.Equal(t, want, w.Code)
		require.NotContains(t, w.Body.String(), "local-only")
		return w.Body.String()
	}
	request("GET", "auth/status", "", "", 200)
	request("GET", "companies", "", "", 401)
	request("POST", "auth/init", "bad", "", 400)
	request("POST", "auth/init", `{"password":"wrong"}`, "", 403)
	const init = `{"password":"local-only"}`
	var session struct{ Token string }
	require.NoError(t, json.Unmarshal([]byte(request("POST", "auth/init", init, "", 200)), &session))
	require.NotEmpty(t, session.Token)
	request("POST", "auth/init", init, "", 409)
	request("GET", "companies", "", "unknown", 401)
	require.JSONEq(t, "[]", request("GET", "companies", "", session.Token, 200))
	companies = `[{"name":"fixture"}]`
	require.JSONEq(t, companies, request("GET", "companies", "", session.Token, 200))
	readErr = errors.New("private-text")
	require.NotContains(t, request("GET", "companies", "", session.Token, 503), "private-text")
}
