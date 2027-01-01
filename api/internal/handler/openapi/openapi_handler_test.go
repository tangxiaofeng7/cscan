package openapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/rest/pathvar"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

const testSecret = "openapi-test-secret"

func TestOpenAPIMalformedDetailID(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"assets": OpenAssetDetailHandler(nil),
		"certs":  OpenCertDetailHandler(nil),
		"vulns":  OpenVulnDetailHandler(nil),
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/api/open/v1/"+name+"/invalid", nil)
			w := httptest.NewRecorder()
			handler(w, pathvar.WithVars(r, map[string]string{"id": "invalid"}))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("invalid ID should be rejected before the database lookup, got %d", w.Code)
			}
		})
	}
}

func patLookup(scopes []string) middleware.PATLookup {
	return func(ctx context.Context, token string) (middleware.PATIdentity, error) {
		return middleware.PATIdentity{UserID: primitive.NewObjectID(), Role: "user", Status: model.StatusEnable, TokenID: primitive.NewObjectID(), Scopes: scopes}, nil
	}
}

func buildWrapped(t *testing.T, scopes []string, s *svc.ServiceContext) http.HandlerFunc {
	t.Helper()
	authM := middleware.NewAuthMiddleware(testSecret).
		WithPAT(patLookup(scopes), nil, nil)
	limiter := middleware.NewTokenRateLimiter(1000, time.Minute)
	t.Cleanup(limiter.Stop)
	h := OpenAssetsHandler(s)
	return authM.Handle(limiter.Handle(h))
}

func doReq(h http.HandlerFunc, method, token, wsId string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/open/v1/assets", nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	if wsId != "" {
		r.Header.Set("X-Workspace-Id", wsId)
	}
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

func TestOpenAPI_NoToken_401(t *testing.T) {
	h := buildWrapped(t, []string{"readonly"}, nil)
	w := doReq(h, http.MethodGet, "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}

func TestOpenAPI_WrongScope_403(t *testing.T) {
	h := buildWrapped(t, []string{"asset"}, nil) // 无 readonly
	w := doReq(h, http.MethodGet, "cscan_pat_x", "ws1")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", w.Code)
	}
}

func checkWithoutWorkspace(t *testing.T, scope string) {
	t.Helper()
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("empty page", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateSuccessResponse(), mtest.CreateCursorResponse(0, "fixture.asset", mtest.FirstBatch))
		h := buildWrapped(mt.T, []string{scope}, &svc.ServiceContext{MongoDB: mt.DB})
		w := doReq(h, http.MethodGet, "cscan_pat_x", "")
		require.Equal(mt, http.StatusOK, w.Code)
		require.JSONEq(mt, `{"code":0,"msg":"ok","data":{"items":[],"total":0,"page":1,"pageSize":20}}`, w.Body.String())
	})
}

func TestOpenAPI_ReadOnlyScope_NoWorkspaceRequired(t *testing.T) {
	checkWithoutWorkspace(t, "readonly")
}

func TestOpenAPI_NonGet_405(t *testing.T) {
	h := buildWrapped(t, []string{"readonly"}, nil)
	w := doReq(h, http.MethodPost, "cscan_pat_x", "ws1")
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", w.Code)
	}
}

func TestOpenAPI_WildcardScope_NoWorkspaceRequired(t *testing.T) {
	checkWithoutWorkspace(t, "*")
}

func TestOpenAPIErrorBoundary(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	const private = "private-diagnostic"
	for name, makeHandler := range map[string]func(*svc.ServiceContext) http.HandlerFunc{
		"assets": OpenAssetsHandler, "vulns": OpenVulnsHandler, "certs": OpenCertsHandler,
		"assets/:id": OpenAssetDetailHandler, "vulns/:id": OpenVulnDetailHandler, "certs/:id": OpenCertDetailHandler,
	} {
		mt.Run(name, func(mt *mtest.T) {
			h := makeHandler(&svc.ServiceContext{MongoDB: mt.DB})
			check := func(query, id string, status int) {
				mt.Helper()
				req := httptest.NewRequest(http.MethodGet, "/api/open/v1/"+name+query, nil)
				w := httptest.NewRecorder()
				h(w, pathvar.WithVars(req, map[string]string{"id": id}))
				require.Equal(mt, status, w.Code)
				require.NotContains(mt, w.Body.String(), private)
				var reply struct {
					Code int
					Msg  string
				}
				require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &reply))
				require.Equal(mt, status, reply.Code)
				require.NotEmpty(mt, reply.Msg)
			}
			check("?page="+private, private, http.StatusBadRequest)
			id := primitive.NewObjectID().Hex()
			// Asset and vulnerability models create their indexes once per database.
			if !strings.HasPrefix(name, "certs") {
				mt.AddMockResponses(mtest.CreateSuccessResponse())
			}
			mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 13, Message: "不存在 " + private}))
			check("", id, http.StatusInternalServerError)
			if strings.HasSuffix(name, "/:id") {
				mt.AddMockResponses(mtest.CreateCursorResponse(0, "fixture.empty", mtest.FirstBatch))
				check("", id, http.StatusBadRequest)
			}
		})
	}
}
