package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
)

func TestPersonalFormSelection(t *testing.T) {
	read := func(query, body string, target any) bool {
		r := httptest.NewRequest(http.MethodPost, "/"+query, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json; charset=utf-8")
		r.ContentLength = -1
		return ReadManagementWrite(httptest.NewRecorder(), r, target)
	}
	for _, tc := range []struct {
		name, body, extra string
		form              func() any
	}{
		{"create", `{"username":"member","password":"fixture","status":"enable","role":"user","avatar":""}`,
			`"revision":"stale"`, func() any { return new(types.UserCreateReq) }},
		{"profile", `{"username":"member","email":"member@example.invalid","phone":"","avatar":null}`,
			`"role":"user"`, func() any { return new(types.UserProfileUpdateReq) }},
		{"password", `{"oldPassword":"old-fixture","newPassword":"new-fixture"}`,
			`"userId":"other"`, func() any { return new(types.UserPasswordChangeReq) }},
		{"avatar", `{"avatar":"/static/avatars/test.png"}`,
			`"username":"other"`, func() any { return new(types.UserUpdateAvatarReq) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.True(t, read("", tc.body, tc.form()))
			for _, query := range []string{"?", "?userId=other", "?id=%"} {
				require.False(t, read(query, tc.body, tc.form()), query)
			}
			for _, extra := range []string{tc.extra, `"id":"other"`, `"Id":null`} {
				require.False(t, read("", "{"+extra+","+tc.body[1:], tc.form()), extra)
			}
			require.False(t, read("", tc.body+" {}", tc.form()))
		})
	}

	// Older clients include userId on avatar changes. Only the authenticated
	// identity is used to select the account.
	var avatar types.UserUpdateAvatarReq
	require.True(t, read("", `{"avatar":"/static/avatars/test.png","userId":"other"}`, &avatar))
	require.Equal(t, "/static/avatars/test.png", avatar.Avatar)
	var profile types.UserProfileUpdateReq
	require.True(t, read("", `{"phone":"","email":null}`, &profile))
	require.Nil(t, profile.Email)
	require.Nil(t, profile.Avatar)
	require.NotNil(t, profile.Phone)
	require.Empty(t, *profile.Phone)
}
