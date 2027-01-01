package notify

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/pkg/response"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func proxyRequest(t *testing.T, handler http.HandlerFunc, body string, status int) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler(w, r)
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	require.Equal(t, status, w.Code)
	require.NotContains(t, w.Body.String(), "fixture-private")
	var reply response.Response
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
	if status == http.StatusOK {
		require.Zero(t, reply.Code)
		require.NotNil(t, reply.Data)
	} else {
		require.Equal(t, status, reply.Code)
		require.Nil(t, reply.Data)
	}
	return w.Body.String()
}

func TestProxyConfigStrictInput(t *testing.T) {
	get, save := ProxyConfigGetHandler(nil), ProxyConfigSaveHandler(nil)
	for _, handler := range []http.HandlerFunc{get, save} {
		for _, body := range []string{
			"null", "[]", "{} {}", "{} null", "{} fixture-private",
			`{"fixture-private":true}`, `{"fixture-private":`,
			"{}" + strings.Repeat(" ", maxProxyConfigBytes),
		} {
			proxyRequest(t, handler, body, http.StatusBadRequest)
		}
	}
	proxyRequest(t, save, "", http.StatusBadRequest)
	proxyRequest(t, save, `{"revision":0,"notifyNodeId":"obsolete","nodes":[]}`, http.StatusBadRequest)
	proxyRequest(t, save, `{"nodes":[{"fixture-private":"value"}]}`, http.StatusBadRequest)
	proxyRequest(t, get, `{"nodes":[]}`, http.StatusBadRequest)
}

func TestProxyConfigHandlers(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("empty config and credential save", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoDB: mt.DB}
		for _, body := range []string{"", "{}"} {
			mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.proxy_config", mtest.FirstBatch))
			proxyRequest(mt.T, ProxyConfigGetHandler(s), body, http.StatusOK)
		}
		mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "fixture-private"}))
		const body = `{"revision":0,"nodes":[{"id":"0123456789abcdef01234567",
			"name":"Office","protocol":"https","host":"proxy.example.org","port":8443,"enabled":true,
			"username":"admin","password":"fixture-private","remark":""}]}`
		proxyRequest(mt.T, ProxyConfigSaveHandler(s), body, http.StatusInternalServerError)
		mt.Setenv("CSCAN_PROXY_KEY", "")
		s.Config.Redis.Pass = "shared-redis-fixture"
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.proxy_config", mtest.FirstBatch),
			mtest.CreateSuccessResponse(bson.E{Key: "n", Value: int32(1)}))
		result := proxyRequest(mt.T, ProxyConfigSaveHandler(s), body, http.StatusOK)
		require.JSONEq(mt, `{"code":0,"msg":"success","data":{"revision":1,
			"scanRoute":{"enabled":false,"nodeIds":[],"phases":["domainscan","portscan","portidentify","fingerprint","brutescan","dirscan","jsfinder","poc"]},
			"nodes":[{"id":"0123456789abcdef01234567","name":"Office","protocol":"https",
			"host":"proxy.example.org","port":8443,"enabled":true,"username":"admin","remark":"","hasPassword":true}]}}`, result)
	})
}

func TestProxyConfigWrappedErrors(t *testing.T) {
	for err, status := range map[error]int{
		logic.ErrProxyInvalid:  http.StatusBadRequest,
		logic.ErrProxyConflict: http.StatusConflict,
	} {
		w := httptest.NewRecorder()
		writeProxyConfig(w, logic.ProxyConfigSnapshot{}, fmt.Errorf("fixture-private: %w", err))
		require.Equal(t, status, w.Code)
		require.NotContains(t, w.Body.String(), "fixture-private")
	}
}

func TestProxyConfigSaveRecordsActor(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("session identity reaches the audit trail", func(mt *mtest.T) {
		actor := primitive.NewObjectID()
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.proxy_config", mtest.FirstBatch),
			mtest.CreateSuccessResponse(bson.E{Key: "n", Value: int32(1)}))
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"revision":0,"nodes":[]}`))
		r.Header.Set("Content-Type", "application/json")
		ctx := context.WithValue(context.Background(), middleware.UserIdKey, actor.Hex())
		r = r.WithContext(context.WithValue(ctx, middleware.UsernameKey, "Taylor"))
		w := httptest.NewRecorder()
		ProxyConfigSaveHandler(&svc.ServiceContext{MongoDB: mt.DB})(w, r)
		require.Equal(mt, http.StatusOK, w.Code)
		pushed := mt.GetAllStartedEvents()[1].Command.Lookup("updates").Array().Index(0).Value().Document().
			Lookup("u").Document().Lookup("$push").Document().Lookup("history").Document().Lookup("$each").Array().Index(0).Value().Document()
		var record model.ProxyHistoryEvent
		require.NoError(mt, bson.Unmarshal(pushed, &record))
		require.Equal(mt, model.ProxyHistoryEvent{ActorID: actor.Hex(), ActorName: "Taylor", Outcome: model.ProxyOutcomeSuccess, Revision: 1, At: record.At}, record)
	})
}

func TestProxyHistoryHandler(t *testing.T) {
	for _, body := range []string{"", "null", "[]", `{}`, `{"page":0}`, `{"page":1,"pageSize":51}`,
		`{"page":1,"pageSize":10,"outcome":"other"}`, `{"page":1,"pageSize":10,"actor":"fixture-private"}`} {
		proxyRequest(t, ProxyConfigHistoryHandler(nil), body, http.StatusBadRequest)
	}
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("page", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.proxy_config", mtest.FirstBatch,
			bson.D{{Key: "total", Value: int32(1)}, {Key: "list", Value: bson.A{bson.D{
				{Key: "at", Value: primitive.NewDateTimeFromTime(time.Unix(0, 0))}, {Key: "actor_id", Value: ""},
				{Key: "actor_name", Value: "Taylor"}, {Key: "ip", Value: "192.0.2.10"},
				{Key: "outcome", Value: "success"}, {Key: "revision", Value: int64(2)},
			}}}}))
		result := proxyRequest(mt.T, ProxyConfigHistoryHandler(&svc.ServiceContext{MongoDB: mt.DB}),
			`{"page":1,"pageSize":10,"outcome":"success"}`, http.StatusOK)
		require.JSONEq(mt, `{"code":0,"msg":"success","data":{"total":1,"list":[{"at":"1970-01-01T00:00:00Z","actorId":"",
			"actorName":"Taylor","ip":"192.0.2.10","outcome":"success","revision":2}]}}`, result)
	})
	mt.Run("store failure", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "fixture-private"}))
		proxyRequest(mt.T, ProxyConfigHistoryHandler(&svc.ServiceContext{MongoDB: mt.DB}), `{"page":1,"pageSize":10}`, http.StatusServiceUnavailable)
	})
}
