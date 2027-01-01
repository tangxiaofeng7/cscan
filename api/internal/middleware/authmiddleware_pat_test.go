package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// buildMW 构造一个 AuthMiddleware，注入测试用 PAT 查询表
func buildMW(lookup map[string]lookupResult) *AuthMiddleware {
	mw := NewAuthMiddleware("test-secret")
	mw.UserModel = nil
	mw.PATLookup = func(ctx context.Context, token string) (PATIdentity, error) {
		if r, ok := lookup[token]; ok {
			return PATIdentity{UserID: r.userId, Role: r.role, Status: r.status, TokenID: r.tokenId, Scopes: r.scopes}, nil
		}
		return PATIdentity{}, nil
	}
	mw.PATRecorder = nil
	return mw
}

type lookupResult struct {
	userId  primitive.ObjectID
	role    string
	status  string
	tokenId primitive.ObjectID
	scopes  []string
}

func TestPATRateLimitUsesIndependentPrivateKeys(t *testing.T) {
	tokens := []string{"cscan_pat_same_test_prefix_1234567890_first", "cscan_pat_same_test_prefix_1234567890_second"}
	records := make(map[string]lookupResult)
	for _, token := range tokens {
		records[token] = lookupResult{
			userId: primitive.NewObjectID(), role: "user", status: model.StatusEnable, tokenId: primitive.NewObjectID(),
		}
	}
	limiter := NewTokenRateLimiter(1, 5*time.Second)
	t.Cleanup(limiter.Stop)
	h := buildMW(records).WithRateLimiter(limiter).Handle(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	request := func(token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/user/profile/get", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	for _, token := range tokens {
		assert.Equal(t, http.StatusOK, request(token).Code)
		limited := request(token)
		assert.Equal(t, http.StatusTooManyRequests, limited.Code)
		assert.Equal(t, "5", limited.Header().Get("Retry-After"))
	}
	limiter.mu.Lock()
	defer limiter.mu.Unlock()
	for key := range limiter.buckets {
		assert.NotContains(t, key, model.PATPrefix)
	}
}

func TestPATRoute_Success(t *testing.T) {
	uid := primitive.NewObjectID()
	mw := buildMW(map[string]lookupResult{
		"cscan_pat_valid_token": {userId: uid, role: "user", status: model.StatusEnable, tokenId: primitive.NewObjectID()},
	})

	var capturedUserId string
	handler := mw.Handle(func(w http.ResponseWriter, r *http.Request) {
		capturedUserId = GetUserId(r.Context())
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/list", nil)
	req.Header.Set("Authorization", "Bearer cscan_pat_valid_token")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, uid.Hex(), capturedUserId)
}

func TestPATRoute_UnknownToken_Unauthorized(t *testing.T) {
	mw := buildMW(map[string]lookupResult{})

	handler := mw.Handle(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("下游不应被调用")
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/list", nil)
	req.Header.Set("Authorization", "Bearer cscan_pat_unknown")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestBearerHeaderAndPeerAddress(t *testing.T) {
	const token = "cscan_pat_example"
	mw := buildMW(map[string]lookupResult{token: {userId: primitive.NewObjectID(), tokenId: primitive.NewObjectID(), status: model.StatusEnable}})
	handler := mw.Handle(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	for _, tc := range []struct {
		name    string
		headers []string
		want    int
	}{
		{"URL alone", nil, 401},
		{"ambiguous", []string{"Bearer " + token, "Bearer " + token}, 401},
		{"wrong scheme", []string{"Basic " + token}, 401},
		{"valid header", []string{"bearer  " + token}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/api/v1/user/profile/get?token="+token, nil)
			for _, h := range tc.headers {
				r.Header.Add("Authorization", h)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, r)
			assert.Equal(t, tc.want, rec.Code)
		})
	}
	for remote, want := range map[string]string{
		"[2001:db8::2]:1234": "2001:db8::2", "2001:db8::2": "2001:db8::2",
		"[::ffff:192.0.2.10]:1234": "192.0.2.10", "192.0.2.1:80": "192.0.2.1", "bad-host": "",
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		r.Header.Set("X-Real-IP", "198.51.100.7")
		r.Header.Set("X-Forwarded-For", "198.51.100.1, 198.51.100.2")
		assert.Equal(t, want, clientIP(r), remote)
	}
}

func TestPATRoute_DisabledToken_Unauthorized(t *testing.T) {
	uid := primitive.NewObjectID()
	mw := buildMW(map[string]lookupResult{
		"cscan_pat_revoked": {userId: uid, role: "user", status: model.StatusDisable, tokenId: primitive.NewObjectID()},
	})

	handler := mw.Handle(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("已吊销 Token 不应通过")
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/list", nil)
	req.Header.Set("Authorization", "Bearer cscan_pat_revoked")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestPATRoute_DisabledUser_Unauthorized(t *testing.T) {
	uid := primitive.NewObjectID()
	mw := buildMW(map[string]lookupResult{
		"cscan_pat_user_disabled": {userId: uid, role: "user", status: model.StatusDisable, tokenId: primitive.NewObjectID()},
	})

	handler := mw.Handle(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("已禁用用户的 Token 不应通过")
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/list", nil)
	req.Header.Set("Authorization", "Bearer cscan_pat_user_disabled")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestPATRoute_NoAuth_Unauthorized(t *testing.T) {
	mw := buildMW(map[string]lookupResult{})
	handler := mw.Handle(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("下游不应被调用")
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/list", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}

// 验证 PAT 路径不带异步 recorder 也能正常工作（避免 nil panic）
func TestPATRoute_NilRecorder_NoPanic(t *testing.T) {
	uid := primitive.NewObjectID()
	mw := NewAuthMiddleware("test-secret")
	mw.PATLookup = func(ctx context.Context, token string) (PATIdentity, error) {
		return PATIdentity{UserID: uid, Role: "user", Status: model.StatusEnable, TokenID: primitive.NewObjectID()}, nil
	}
	mw.PATRecorder = nil

	called := false
	handler := mw.Handle(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/x", nil)
	req.Header.Set("Authorization", "Bearer cscan_pat_x")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.True(t, called)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestPATRoute_ScopeAllowed_PassThrough(t *testing.T) {
	uid := primitive.NewObjectID()
	mw := buildMW(map[string]lookupResult{
		"cscan_pat_scope_asset": {userId: uid, role: "user", status: model.StatusEnable, tokenId: primitive.NewObjectID(), scopes: []string{"asset"}},
	})

	called := false
	handler := mw.Handle(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/asset/list", nil)
	req.Header.Set("Authorization", "Bearer cscan_pat_scope_asset")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.True(t, called)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestPATRoute_ScopeDenied_Forbidden(t *testing.T) {
	uid := primitive.NewObjectID()
	mw := buildMW(map[string]lookupResult{
		"cscan_pat_scope_asset": {userId: uid, role: "user", status: model.StatusEnable, tokenId: primitive.NewObjectID(), scopes: []string{"asset"}},
	})

	handler := mw.Handle(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("scope 外路由不应被调用")
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/list", nil)
	req.Header.Set("Authorization", "Bearer cscan_pat_scope_asset")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func TestPATRoute_ScopeAll_PassThrough(t *testing.T) {
	uid := primitive.NewObjectID()
	mw := buildMW(map[string]lookupResult{
		"cscan_pat_scope_all": {userId: uid, role: "user", status: model.StatusEnable, tokenId: primitive.NewObjectID(), scopes: []string{"*"}},
	})

	called := false
	handler := mw.Handle(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/asset/list", nil)
	req.Header.Set("Authorization", "Bearer cscan_pat_scope_all")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.True(t, called)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestPATRoute_NilScopes_TreatedAsAll(t *testing.T) {
	uid := primitive.NewObjectID()
	mw := buildMW(map[string]lookupResult{
		"cscan_pat_nil_scope": {userId: uid, role: "user", status: model.StatusEnable, tokenId: primitive.NewObjectID(), scopes: nil},
	})

	called := false
	handler := mw.Handle(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/asset/list", nil)
	req.Header.Set("Authorization", "Bearer cscan_pat_nil_scope")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.True(t, called)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestPATRoute_ScopeCRUD_GranularPassThrough(t *testing.T) {
	uid := primitive.NewObjectID()
	mw := buildMW(map[string]lookupResult{
		"cscan_pat_asset_read": {userId: uid, role: "user", status: model.StatusEnable, tokenId: primitive.NewObjectID(), scopes: []string{"asset:read"}},
	})

	called := false
	handler := mw.Handle(func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/asset/list", nil)
	req.Header.Set("Authorization", "Bearer cscan_pat_asset_read")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.True(t, called)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestPATRoute_ScopeCRUD_GranularForbidden(t *testing.T) {
	uid := primitive.NewObjectID()
	mw := buildMW(map[string]lookupResult{
		"cscan_pat_asset_read": {userId: uid, role: "user", status: model.StatusEnable, tokenId: primitive.NewObjectID(), scopes: []string{"asset:read"}},
	})

	handler := mw.Handle(func(w http.ResponseWriter, r *http.Request) {
		t.Fatalf("asset:read 不应放行 asset:delete 路由")
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/asset/delete", nil)
	req.Header.Set("Authorization", "Bearer cscan_pat_asset_read")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusForbidden, rec.Code)
}
