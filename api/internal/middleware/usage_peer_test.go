package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestPATUsageRecordsDirectPeer(t *testing.T) {
	const token = "cscan_pat_local_fixture"
	mw := buildMW(map[string]lookupResult{
		token: {userId: primitive.NewObjectID(), tokenId: primitive.NewObjectID(), role: "user", status: model.StatusEnable},
	})
	recorded := make(chan string, 1)
	mw.PATRecorder = func(_ context.Context, _ primitive.ObjectID, ip string) { recorded <- ip }
	handler := mw.Handle(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	for remote, want := range map[string]string{
		"127.0.0.1:8080": "127.0.0.1", "[::1]:8080": "::1", "unknown:8080": "",
	} {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/user/list", nil)
		r.RemoteAddr = remote
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("X-Forwarded-For", "unverified, 192.0.2.1")
		r.Header.Set("X-Real-IP", "untrusted")
		w := httptest.NewRecorder()
		handler(w, r)
		require.Equal(t, http.StatusOK, w.Code)
		select {
		case ip := <-recorded:
			require.Equal(t, want, ip)
		case <-time.After(3 * time.Second):
			t.Fatal("missing usage record")
		}
	}
}
