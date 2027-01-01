package handler

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type managementAPI struct {
	app *rest.Serverless
	s   *svc.ServiceContext
}

func newManagementAPI(t *testing.T) managementAPI {
	t.Helper()
	s, _, _, _ := grantFixture(t)
	s.Config.Auth.AccessSecret = primitive.NewObjectID().Hex() + primitive.NewObjectID().Hex()
	s.Config.Auth.AccessExpire = 3600
	s.Config.Mongo.DbName = s.MongoDB.Name()
	s.MongoClient = s.MongoDB.Client()
	app, _ := boundaryServer(t, s)
	return managementAPI{app, s}
}

func (a managementAPI) check(t *testing.T, token, method, path string, input any, status, code int, out any) {
	t.Helper()
	body, err := json.Marshal(input)
	require.NoError(t, err)
	req := httptest.NewRequestWithContext(t.Context(), method, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	a.app.Serve(w, req)
	require.Equal(t, status, w.Code, path)
	require.Contains(t, w.Result().Header.Get("Cache-Control"), "no-store", path)
	var result struct{ Code *int }
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result), path)
	// The existing role detail success response is a bare RoleInfo.
	if path == "/api/v1/role/detail" && status == 200 && code == 0 {
		require.Nil(t, result.Code)
		var selected types.RoleReq
		var info types.RoleInfo
		require.NoError(t, json.Unmarshal(body, &selected))
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &info))
		require.NotEmpty(t, selected.Name)
		require.Equal(t, selected.Name, info.Name)
		require.NotEmpty(t, info.Id)
		require.NotEmpty(t, info.Revision)
		t.Logf("%s %s http=%d role=valid", method, req.URL.Path, w.Code)
	} else {
		require.NotNil(t, result.Code, path)
		require.Equal(t, code, *result.Code, path)
		if strings.HasPrefix(req.URL.Path, "/api/v1/user/") || strings.HasPrefix(req.URL.Path, "/api/v1/role/") ||
			strings.HasPrefix(req.URL.Path, "/api/v1/organization/") || strings.HasPrefix(req.URL.Path, "/api/v1/branding/config/") ||
			strings.HasPrefix(req.URL.Path, "/api/v1/registration/config/") || strings.HasPrefix(req.URL.Path, "/api/v1/theme/config/") ||
			req.URL.Path == "/api/v1/system/status" || req.URL.Path == "/api/v1/login" || req.URL.Path == "/api/v1/register" ||
			req.URL.Path == "/api/v1/dashboard/summary" || req.URL.Path == "/api/v1/dashboard/changes" || req.URL.Path == "/api/v1/dashboard/resources" {
			t.Logf("%s %s http=%d business=%d", method, req.URL.Path, w.Code, *result.Code)
		}
	}
	if out != nil {
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), out), path)
	}
}

func (a managementAPI) post(t *testing.T, token, path string, input any, code int, out any) {
	t.Helper()
	a.check(t, token, http.MethodPost, "/api/v1/"+path, input, http.StatusOK, code, out)
}

func (a managementAPI) account(t *testing.T, name, role string) (*model.User, string) {
	t.Helper()
	login := types.LoginReq{Username: name, Password: primitive.NewObjectID().Hex()}
	u := &model.User{Username: name, Password: login.Password, Status: model.StatusEnable, Role: role}
	require.NoError(t, a.s.UserModel.Insert(t.Context(), u))
	var reply types.LoginResp
	a.post(t, "", "login", login, 0, &reply)
	require.Equal(t, u.Id.Hex(), reply.UserId)
	require.Equal(t, role, reply.Role)
	require.NotEmpty(t, reply.Token)
	return u, reply.Token
}

func (a managementAPI) uploadAvatar(t *testing.T, token string) string {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("file", "fixture.png")
	require.NoError(t, err)
	require.NoError(t, png.Encode(file, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	require.NoError(t, form.Close())
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/user/avatar/upload", &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	a.app.Serve(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Result().Header.Get("Cache-Control"), "no-store")
	var reply struct {
		Code   *int
		Avatar string
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
	require.NotNil(t, reply.Code)
	require.Zero(t, *reply.Code)
	require.True(t, strings.HasPrefix(reply.Avatar, "/static/avatars/"))
	t.Logf("POST /api/v1/user/avatar/upload http=%d business=%d", w.Code, *reply.Code)
	return reply.Avatar
}

func TestPersonalTokenReactivationMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	owner, session := a.account(t, "grant-owner", model.RoleSuperadmin)
	orgs := a.s.MongoDB.Collection("organization")
	first, second := primitive.NewObjectID(), primitive.NewObjectID()
	for _, id := range []primitive.ObjectID{first, second} {
		_, err := orgs.InsertOne(ctx, bson.M{"_id": id, "name": id.Hex(), "status": model.StatusEnable})
		require.NoError(t, err)
	}
	request := types.UserTokenCreateReq{
		Kind: "api", Name: "organization report", Scopes: []string{"organization:read"},
		ResourceMode: "organizations", OrgIDs: []string{first.Hex(), second.Hex()}, ExpiresType: "permanent",
	}
	var preview logic.TokenPreview
	a.post(t, session, "user/token/preview", request, 0, &preview)
	request.ReviewedRoutes = preview.Routes
	var pat types.UserTokenCreateResp
	a.post(t, session, "user/token/issue", request, 0, &pat)
	id, err := primitive.ObjectIDFromHex(pat.Id)
	require.NoError(t, err)
	change := func(kind, status string, code int) {
		t.Helper()
		req := types.UserTokenSetStatusReq{Id: pat.Id, Kind: kind, Status: status}
		a.post(t, session, "user/token/setStatus", req, code, nil)
		saved, err := a.s.UserTokenModel.FindByIdAndUserId(ctx, id, owner.Id)
		require.NoError(t, err)
		require.NotNil(t, saved)
		require.NotNil(t, saved.APIGrant)
		require.Equal(t, pat.OrgIDs, saved.APIGrant.OrgIDs)
		used, err := a.s.UserTokenModel.CountByUserId(ctx, owner.Id, 0)
		require.NoError(t, err)
		if code != 0 || status == model.StatusDisable {
			require.Equal(t, model.StatusDisable, saved.Status)
			require.Zero(t, used)
		} else {
			require.Equal(t, model.StatusEnable, saved.Status)
			require.EqualValues(t, 1, used)
		}
	}
	setOrgStatus := func(status any) {
		t.Helper()
		result, err := orgs.UpdateByID(ctx, second, bson.M{"$set": bson.M{"status": status}})
		require.NoError(t, err)
		require.EqualValues(t, 1, result.MatchedCount)
	}
	setOrgStatus(model.StatusDisable)
	change("api", model.StatusDisable, 0)
	change("api", model.StatusEnable, 400)
	change("", model.StatusEnable, 400)
	setOrgStatus(bson.M{"invalid": true}) // Cannot decode the authorization record.
	change("api", model.StatusEnable, 503)
	setOrgStatus(model.StatusEnable)
	change("api", model.StatusEnable, 0)
	change("", model.StatusDisable, 0)
	_, err = orgs.DeleteOne(ctx, bson.M{"_id": second})
	require.NoError(t, err)
	change("api", model.StatusEnable, 400)
}

func TestPersonalSessionLifecycleMongo(t *testing.T) {
	t.Chdir(t.TempDir())
	a := newManagementAPI(t)
	ctx := t.Context()
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: "empty", MenuPaths: []string{}}))
	peer, other := a.account(t, "other", "empty")
	login := types.LoginReq{Username: "member", Password: primitive.NewObjectID().Hex() + "Aa1"}
	u := &model.User{Username: login.Username, Password: login.Password, Status: model.StatusEnable, Role: "empty"}
	require.NoError(t, a.s.UserModel.Insert(ctx, u))
	var session types.LoginResp
	a.post(t, "", "login", login, 0, &session)
	token := session.Token
	var menus types.RoleMenusResp
	a.post(t, token, "role/menus/sync", struct{}{}, 0, &menus)
	require.Empty(t, menus.MenuPaths)
	require.False(t, menus.IsAdmin)

	profile := func(key string) types.UserProfileGetResp {
		t.Helper()
		var info types.UserProfileGetResp
		a.post(t, key, "user/profile/get", struct{}{}, 0, &info)
		return info
	}
	before := profile(other)
	require.Equal(t, peer.Id.Hex(), before.Id)
	email := "member@example.invalid"
	a.post(t, token, "user/profile/update", types.UserProfileUpdateReq{Email: &email}, 0, nil)
	avatar := a.uploadAvatar(t, token)
	a.post(t, token, "user/avatar/update", types.UserUpdateAvatarReq{Avatar: avatar}, 0, nil)
	info := profile(token)
	require.Equal(t, u.Id.Hex(), info.Id)
	require.Equal(t, email, info.Email)
	require.Equal(t, avatar, info.Avatar)
	require.Equal(t, before, profile(other))

	onboarded := func(key string) bool {
		t.Helper()
		var state types.UserOnboardingStatusResp
		a.post(t, key, "user/onboarding/status", struct{}{}, 0, &state)
		return state.Done
	}
	require.False(t, onboarded(token))
	a.post(t, token, "user/onboarding/complete", struct{}{}, 0, nil)
	require.True(t, onboarded(token))
	require.False(t, onboarded(other))

	prefs := func(key string) string {
		t.Helper()
		var settings types.GetScanConfigResp
		a.post(t, key, "user/scanConfig/get", struct{}{}, 0, &settings)
		return settings.Config
	}
	const data = `{"view":"compact"}`
	a.post(t, token, "user/scanConfig/save", types.SaveScanConfigReq{Config: data}, 0, nil)
	var bad types.BaseResp
	a.post(t, token, "user/scanConfig/save", map[string]any{"config": []string{"private-field"}}, 400, &bad)
	require.Equal(t, "个人配置参数格式错误", bad.Msg)
	require.Equal(t, data, prefs(token))
	require.Empty(t, prefs(other))

	var catalog types.UserTokenScopeListResp
	a.post(t, token, "user/token/scopes", struct{}{}, 0, &catalog)
	require.True(t, slices.ContainsFunc(catalog.List, func(s types.UserTokenScopeItem) bool { return s.Value == "user:read" }))
	list := func(key string) types.UserTokenListResp {
		t.Helper()
		var rows types.UserTokenListResp
		a.post(t, key, "user/token/list", struct{}{}, 0, &rows)
		return rows
	}
	grant := types.UserTokenCreateReq{
		Kind: "api", Name: "self", ExpiresType: "permanent", ResourceMode: "account", Scopes: []string{"user:read"},
	}
	var preview logic.TokenPreview
	a.post(t, token, "user/token/preview", grant, 0, &preview)
	require.Contains(t, preview.Routes, "POST /api/v1/user/profile/get")
	require.Empty(t, list(token).List)
	grant.ReviewedRoutes = preview.Routes
	var issued, legacy types.UserTokenCreateResp
	a.post(t, token, "user/token/issue", grant, 0, &issued)
	a.post(t, token, "user/token/create", bson.M{"name": "legacy", "scopes": grant.Scopes, "expiresAt": 0}, 0, &legacy)
	require.Equal(t, 2, list(token).Used)
	require.Empty(t, list(other).List)
	change := types.UserTokenSetStatusReq{Id: issued.Id, Status: model.StatusDisable}
	a.post(t, other, "user/token/setStatus", change, 404, nil)
	require.Equal(t, info, profile(issued.Token))
	a.check(t, issued.Token, "POST", "/api/v1/user/scanConfig/get", struct{}{}, 403, 403, nil)
	a.post(t, token, "user/token/setStatus", change, 0, nil)
	require.Equal(t, 1, list(token).Used)
	a.check(t, issued.Token, "POST", "/api/v1/user/profile/get", struct{}{}, 401, 401, nil)
	change.Status = model.StatusEnable
	a.post(t, token, "user/token/setStatus", change, 0, nil)
	require.Equal(t, info, profile(issued.Token))
	require.Equal(t, info, profile(legacy.Token))

	var changed types.UserPasswordChangeResp
	update := types.UserPasswordChangeReq{OldPassword: login.Password, NewPassword: primitive.NewObjectID().Hex() + "Aa1"}
	a.post(t, token, "user/password/change", update, 0, &changed)
	require.True(t, changed.MustReLogin)
	for _, old := range []string{token, issued.Token, legacy.Token} {
		a.check(t, old, "POST", "/api/v1/user/profile/get", struct{}{}, 401, 401, nil)
	}
	a.check(t, token, "POST", "/api/v1/user/scanConfig/save", types.SaveScanConfigReq{Config: "{}"}, 401, 401, nil)
	login.Password = update.NewPassword
	var fresh types.LoginResp
	a.post(t, "", "login", login, 0, &fresh)
	require.Zero(t, list(fresh.Token).Used)
	a.post(t, fresh.Token, "user/token/setStatus", change, 403, nil)
	require.Equal(t, data, prefs(fresh.Token))
	a.post(t, fresh.Token, "user/scanConfig/save", types.SaveScanConfigReq{Config: "{}"}, 0, nil)
	require.Equal(t, "{}", prefs(fresh.Token))
	// The post-reset token must carry the new account revision, including
	// on self-service routes that don't fetch the entire account.
	var next types.UserTokenCreateResp
	a.post(t, fresh.Token, "user/token/create", bson.M{
		"name": "onboarding", "scopes": []string{"user:read", "user:update"}, "expiresAt": 0,
	}, 0, &next)
	require.True(t, onboarded(next.Token))
	a.post(t, next.Token, "user/onboarding/complete", struct{}{}, 0, nil)
	require.Equal(t, before, profile(other))
}

func TestPersonalPreferenceRevisionMongo(t *testing.T) {
	a := newManagementAPI(t)
	u, token := a.account(t, "preferences", model.RoleUser)
	_, peer := a.account(t, "unrelated", model.RoleUser)
	type snapshot struct {
		Config   string
		Revision string
	}
	read := func(t *testing.T, key string) snapshot {
		t.Helper()
		var current snapshot
		a.post(t, key, "user/scanConfig/get", struct{}{}, 0, &current)
		return current
	}
	save := func(t *testing.T, body any, code int) snapshot {
		t.Helper()
		var receipt snapshot
		a.post(t, token, "user/scanConfig/save", body, code, &receipt)
		require.Empty(t, receipt.Config)
		if code != 0 {
			require.Empty(t, receipt.Revision)
		}
		return receipt
	}
	const compact = `{"view":"compact"}`
	const wide = `{"view":"wide"}`
	t.Run("upgrade a populated pre-revision document", func(t *testing.T) {
		legacy, session := a.account(t, "legacy-preferences", model.RoleUser)
		// Seed the old shape directly. Even a legacy API write now creates a revision.
		users := a.s.MongoDB.Collection(model.UserCollection)
		result, err := users.UpdateOne(t.Context(), bson.M{
			"_id": legacy.Id, "session_version": bson.M{"$exists": false},
			"scan_config_revision": bson.M{"$exists": false}, "scan_config_guarded": bson.M{"$exists": false},
		}, bson.M{"$set": bson.M{"scan_config": compact}})
		require.NoError(t, err)
		require.EqualValues(t, 1, result.MatchedCount)
		original := read(t, session)
		require.Equal(t, snapshot{compact, "initial"}, original)
		var receipt types.SaveScanConfigResp
		a.post(t, session, "user/scanConfig/save", types.SaveScanConfigReq{Config: wide, Revision: original.Revision}, 0, &receipt)
		require.Regexp(t, `^[a-f0-9]{24}$`, receipt.Revision)
		upgraded := snapshot{wide, receipt.Revision}
		require.Equal(t, upgraded, read(t, session))
		for _, rev := range []string{"", original.Revision} {
			a.post(t, session, "user/scanConfig/save", types.SaveScanConfigReq{Config: compact, Revision: rev}, 409, nil)
			require.Equal(t, upgraded, read(t, session))
		}
	})
	before := read(t, token)
	require.Equal(t, snapshot{Revision: "initial"}, before)
	require.Equal(t, before, read(t, token))
	saved := save(t, bson.M{"config": compact, "revision": before.Revision}, 0)
	require.NotEmpty(t, saved.Revision)
	require.NotEqual(t, before.Revision, saved.Revision)
	t.Run("two views of a legacy account", func(t *testing.T) {
		save(t, bson.M{"config": wide, "revision": before.Revision}, 409)
		require.Equal(t, snapshot{compact, saved.Revision}, read(t, token))
	})
	t.Run("personal writes are independent", func(t *testing.T) {
		before := read(t, token)
		require.NotEmpty(t, before.Revision)
		require.NotEqual(t, "initial", before.Revision)
		a.post(t, token, "user/onboarding/complete", struct{}{}, 0, nil)
		require.Equal(t, before, read(t, token))
		var denied snapshot
		a.post(t, peer, "user/scanConfig/save", bson.M{"config": wide, "revision": before.Revision}, 409, &denied)
		require.Equal(t, snapshot{Revision: "initial"}, read(t, peer))
		saved := save(t, bson.M{"config": wide, "revision": before.Revision}, 0)
		require.NotEmpty(t, saved.Revision)
		require.NotEqual(t, before.Revision, saved.Revision)
		require.Equal(t, snapshot{wide, saved.Revision}, read(t, token))
		row, err := a.s.UserModel.FindByObjectId(t.Context(), u.Id)
		require.NoError(t, err)
		require.True(t, row.OnboardingDone)
		require.Zero(t, row.SessionVersion)
	})
	t.Run("invalid or missing revision cannot remove protection", func(t *testing.T) {
		before := read(t, token)
		save(t, bson.M{"config": compact}, 409)
		for _, value := range []any{"", nil, false, 42, "invalid", []string{"initial"}} {
			save(t, bson.M{"config": compact, "revision": value}, 400)
		}
		save(t, json.RawMessage(`{"config":"{}","revision":"initial","revision":"initial"}`), 400)
		save(t, json.RawMessage(`{"config":"{}","config":"{}"}`), 400)
		require.Equal(t, before, read(t, token))
	})
	t.Run("legacy writes invalidate a pending edit", func(t *testing.T) {
		first := read(t, peer)
		a.post(t, peer, "user/scanConfig/save", bson.M{"config": compact}, 0, nil)
		second := read(t, peer)
		require.NotEqual(t, first.Revision, second.Revision)
		a.post(t, peer, "user/scanConfig/save", bson.M{"config": wide}, 0, nil)
		a.post(t, peer, "user/scanConfig/save", bson.M{"config": compact, "revision": second.Revision}, 409, nil)
		require.Equal(t, wide, read(t, peer).Config)
	})
	t.Run("invalid request boundaries preserve the current snapshot", func(t *testing.T) {
		before := read(t, token)
		body, err := json.Marshal(types.SaveScanConfigReq{Config: `{"view":"other"}`, Revision: before.Revision})
		require.NoError(t, err)
		for _, tc := range []struct{ name, suffix string }{
			{"second JSON value", " {}"},
			{"one byte over 8 MiB", strings.Repeat(" ", (8<<20)+1-len(body))},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/user/scanConfig/save", strings.NewReader(string(body)+tc.suffix))
				// Exercise the handler's read limit even when no length was declared.
				r.ContentLength = -1
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Authorization", "Bearer "+token)
				w := httptest.NewRecorder()
				a.app.Serve(w, r)
				require.Equal(t, http.StatusOK, w.Code)
				require.JSONEq(t, `{"code":400,"msg":"个人配置参数格式错误"}`, w.Body.String())
				require.Equal(t, before, read(t, token))
			})
		}
	})
	t.Run("simultaneous writes have one winner", func(t *testing.T) {
		before := read(t, token)
		start := make(chan struct{})
		results := make(chan *httptest.ResponseRecorder, 2)
		for _, data := range []string{compact, wide} {
			raw, err := json.Marshal(bson.M{"config": data, "revision": before.Revision})
			require.NoError(t, err)
			r := httptest.NewRequestWithContext(t.Context(), "POST", "/api/v1/user/scanConfig/save", bytes.NewReader(raw))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer "+token)
			go func() {
				<-start
				w := httptest.NewRecorder()
				a.app.Serve(w, r)
				results <- w
			}()
		}
		close(start)
		var codes []int
		var winningRevision string
		for range 2 {
			w := <-results
			require.Equal(t, http.StatusOK, w.Code)
			var reply struct {
				Code     *int
				Revision string
			}
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
			require.NotNil(t, reply.Code)
			codes = append(codes, *reply.Code)
			if *reply.Code == 0 {
				winningRevision = reply.Revision
			}
		}
		require.ElementsMatch(t, []int{0, 409}, codes)
		after := read(t, token)
		require.NotEqual(t, before.Revision, winningRevision)
		require.Equal(t, winningRevision, after.Revision)
		save(t, bson.M{"config": "{}", "revision": before.Revision}, 409)
		require.Equal(t, after, read(t, token))
	})
}

func TestRegisteredSessionBoundariesMongo(t *testing.T) {
	a := newManagementAPI(t)
	ctx := t.Context()
	require.NoError(t, a.s.RoleModel.Insert(ctx, &model.Role{Name: "empty", MenuPaths: []string{}}))
	_, limited := a.account(t, "limited", "empty")
	u, revoked := a.account(t, "former", model.RoleSuperadmin)
	a.post(t, revoked, "role/list", struct{}{}, 0, nil)
	// Restoring the same account and role must not restore a previous session.
	for _, status := range []string{model.StatusDisable, model.StatusEnable} {
		require.NoError(t, a.s.UserModel.UpdateAccount(ctx, u, bson.M{"status": status}))
		current, err := a.s.UserModel.FindById(ctx, u.Id.Hex())
		require.NoError(t, err)
		require.NotNil(t, current)
		require.Equal(t, status, current.Status)
		u = current
	}
	require.EqualValues(t, 2, u.SessionVersion)
	_, admin := a.account(t, "manager", model.RoleSuperadmin)
	var organizations types.OrganizationListResp
	a.post(t, admin, "organization/list", struct{}{}, 0, &organizations)
	require.Len(t, organizations.List, 3)
	org := organizations.List[0]
	grant := types.UserTokenCreateReq{
		Kind: "api", Name: "org-only", ExpiresType: "permanent", ResourceMode: "organizations",
		OrgIDs: []string{org.Id}, Scopes: []string{"organization:read"},
	}
	var preview logic.TokenPreview
	a.post(t, admin, "user/token/preview", grant, 0, &preview)
	require.Equal(t, []string{"POST /api/v1/organization/list"}, preview.Routes)
	grant.ReviewedRoutes = preview.Routes
	var issued types.UserTokenCreateResp
	a.post(t, admin, "user/token/issue", grant, 0, &issued)
	require.NotEmpty(t, issued.Token)

	// Keep the exceptions independent of the implementation's permission table.
	self := strings.Fields(`user/profile/get user/profile/update user/avatar/upload user/avatar/update
		user/password/change user/token/create user/token/preview user/token/issue user/token/list
		user/token/setStatus user/token/scopes user/onboarding/status user/onboarding/complete
		user/scanConfig/get user/scanConfig/save role/menus/sync`)
	routes := registeredRoutes(t, a.s)
	require.NotEmpty(t, routes)
	for _, route := range routes {
		t.Run(route.Method+" "+route.Path, func(t *testing.T) {
			path := strings.Replace(route.Path, ":id", org.Id, 1)
			a.check(t, revoked, route.Method, path, struct{}{}, 401, 401, nil)
			name := strings.TrimPrefix(path, "/api/v1/")
			if route.Method != http.MethodPost || !slices.Contains(self, name) {
				a.check(t, limited, route.Method, path, struct{}{}, 403, 403, nil)
			}
			if route.Method == http.MethodPost && name == "organization/list" {
				var visible types.OrganizationListResp
				a.post(t, issued.Token, name, struct{}{}, 0, &visible)
				require.Equal(t, 1, visible.Total)
				require.Len(t, visible.List, 1)
				require.Equal(t, org.Id, visible.List[0].Id)
				require.Nil(t, visible.List[0].BusinessApps)
				return
			}
			a.check(t, issued.Token, route.Method, path, struct{}{}, 403, 403, nil)
		})
	}
	var profile types.UserProfileGetResp
	a.post(t, limited, "user/profile/get", struct{}{}, 0, &profile)
	require.Equal(t, "limited", profile.Username)
	var other types.OrganizationListResp
	a.post(t, issued.Token, "organization/list", types.PageReq{Keyword: organizations.List[1].Id}, 0, &other)
	require.Zero(t, other.Total)
	require.Empty(t, other.List)
	var after types.OrganizationListResp
	a.post(t, admin, "organization/list", struct{}{}, 0, &after)
	require.ElementsMatch(t, organizations.List, after.List)
	var refs types.OrganizationOwnershipResp
	a.post(t, admin, "organization/ownership", types.OrganizationOwnershipReq{Id: org.Id, ReferencesOnly: true}, 0, &refs)
	require.EqualValues(t, 1, refs.References["tokens"])
	a.post(t, admin, "organization/delete", types.OrganizationDeleteReq{Id: org.Id, Revision: org.Revision, ConfirmName: org.Name}, 409, nil)
	a.post(t, issued.Token, "organization/list", struct{}{}, 0, &other)
	require.Equal(t, 1, other.Total)
	require.Len(t, other.List, 1)
	require.Equal(t, org.Id, other.List[0].Id)
	a.post(t, admin, "organization/updateStatus", types.OrganizationUpdateStatusReq{
		Id: org.Id, Revision: org.Revision, Status: model.StatusDisable,
	}, 0, nil)
	a.check(t, issued.Token, "POST", "/api/v1/organization/list", struct{}{}, 403, 403, nil)
}

func TestManagementWritesMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "manager", model.RoleSuperadmin)
	role := types.RoleCreateReq{Name: "viewer", DisplayName: "Viewer", MenuPaths: []string{"/dashboard"}}
	a.post(t, admin, "role/create", role, 0, nil)
	detail := func() types.RoleInfo {
		t.Helper()
		var info types.RoleInfo
		a.post(t, admin, "role/detail", types.RoleReq{Name: role.Name}, 0, &info)
		require.Equal(t, role.Name, info.Name)
		require.NotEmpty(t, info.Revision)
		return info
	}
	before := detail()
	require.Equal(t, role.MenuPaths, before.MenuPaths)
	viewer, limited := a.account(t, "reader", role.Name)
	change := types.RoleUpdateReq{Name: role.Name, Revision: before.Revision, MenuPaths: []string{}}
	a.check(t, limited, "POST", "/api/v1/role/update", change, 403, 403, nil)
	require.Equal(t, before, detail())
	a.post(t, admin, "role/update", change, 0, nil)
	var menus types.RoleMenusResp
	a.post(t, limited, "role/menus/sync", struct{}{}, 0, &menus)
	require.Empty(t, menus.MenuPaths)
	require.False(t, menus.IsAdmin)
	a.check(t, limited, "POST", "/api/v1/dashboard/summary", struct{}{}, 403, 403, nil)
	current := detail()
	require.Empty(t, current.MenuPaths)
	require.NotEqual(t, before.Revision, current.Revision)
	change.MenuPaths = role.MenuPaths
	a.post(t, admin, "role/update", change, 409, nil)
	remove := types.RoleReq{Name: role.Name, Revision: current.Revision}
	a.post(t, admin, "role/delete", remove, 400, nil)
	require.Equal(t, current, detail())
	require.NoError(t, a.s.UserModel.UpdateAccount(t.Context(), viewer, bson.M{"role": model.RoleUser}))
	a.check(t, limited, "POST", "/api/v1/user/profile/get", struct{}{}, 401, 401, nil)
	a.post(t, admin, "role/delete", remove, 0, nil)
	a.post(t, admin, "role/detail", remove, 404, nil)

	org := types.OrganizationSaveReq{Name: "Records", BusinessApps: []string{"Private Registry"}, Status: model.StatusEnable}
	a.post(t, admin, "organization/create", org, 0, nil)
	read := func() types.Organization {
		t.Helper()
		var list types.OrganizationListResp
		a.post(t, admin, "organization/list", types.PageReq{Keyword: org.Name}, 0, &list)
		require.Len(t, list.List, 1)
		require.Equal(t, &org.BusinessApps, list.List[0].BusinessApps)
		return list.List[0]
	}
	first := read()
	var refs types.OrganizationOwnershipResp
	a.post(t, admin, "organization/ownership", types.OrganizationOwnershipReq{Id: first.Id, ReferencesOnly: true}, 0, &refs)
	require.Equal(t, first.Revision, refs.Revision)
	edit := map[string]string{"id": first.Id, "revision": first.Revision, "name": first.Name, "description": "updated"}
	_, reader := a.account(t, "readonly", model.RoleUser)
	a.check(t, reader, "POST", "/api/v1/organization/save", edit, 403, 403, nil)
	require.Equal(t, first, read())
	a.post(t, admin, "organization/save", edit, 0, nil)
	saved := read()
	require.Equal(t, "updated", saved.Description)
	update := types.OrganizationUpdateStatusReq{Id: first.Id, Revision: first.Revision, Status: model.StatusDisable}
	a.post(t, admin, "organization/updateStatus", update, 409, nil)
	require.Equal(t, saved, read())
	update.Revision = saved.Revision
	a.post(t, admin, "organization/updateStatus", update, 0, nil)
	disabled := read()
	require.Equal(t, model.StatusDisable, disabled.Status)
	del := types.OrganizationDeleteReq{Id: first.Id, Revision: disabled.Revision, ConfirmName: "wrong"}
	a.post(t, admin, "organization/delete", del, 400, nil)
	del.ConfirmName = first.Name
	a.check(t, reader, "POST", "/api/v1/organization/delete", del, 403, 403, nil)
	a.post(t, admin, "organization/delete", del, 409, nil)
	require.Equal(t, disabled, read())
	// An omitted application list preserves the existing references. Only an
	// explicit empty list releases them for a subsequent guarded delete.
	org.Id, org.Revision, org.BusinessApps, org.Status = first.Id, disabled.Revision, []string{}, model.StatusDisable
	a.post(t, admin, "organization/save", org, 0, nil)
	del.Revision = read().Revision
	a.post(t, admin, "organization/delete", del, 0, nil)
	var empty types.OrganizationListResp
	a.post(t, admin, "organization/list", types.PageReq{Keyword: first.Id}, 0, &empty)
	require.Zero(t, empty.Total)
	require.Empty(t, empty.List)
}

func TestRegisteredRetiredGroupDeleteMongo(t *testing.T) {
	a := newManagementAPI(t)
	_, admin := a.account(t, "group-auditor", model.RoleSuperadmin)
	const domain = "retained.invalid"
	id := primitive.NewObjectID()
	coll := a.s.MongoDB.Collection("asset")
	_, err := coll.InsertOne(t.Context(), bson.M{"_id": id, "domain": domain, "memo": "retained"})
	require.NoError(t, err)
	before, err := coll.FindOne(t.Context(), bson.M{"_id": id}).Raw()
	require.NoError(t, err)
	var result types.DeleteAssetGroupResp
	a.post(t, admin, "asset/groups/delete", bson.M{"domain": domain}, 410, &result)
	require.Zero(t, result.DeletedCount)
	after, err := coll.FindOne(t.Context(), bson.M{"_id": id}).Raw()
	require.NoError(t, err)
	require.Equal(t, before, after)
	t.Log("POST /api/v1/asset/groups/delete http=200 business=410")
}
