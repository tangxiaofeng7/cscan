package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cscan/api/internal/handler/notify"
	"cscan/api/internal/handler/user"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestBoundedPublicConfigReads(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, handler := range []http.HandlerFunc{
		user.SystemStatusHandler(nil), notify.BrandingConfigGetHandler(nil), notify.ThemeConfigGetHandler(nil),
	} {
		w := httptest.NewRecorder()
		handler(w, httptest.NewRequestWithContext(ctx, http.MethodPost, "/", nil))
		require.Equal(t, 503, w.Code)
		require.NotContains(t, w.Body.String(), "hasUsers")
		require.NotContains(t, w.Body.String(), "system")
	}
	parent, stop := context.WithCancel(t.Context())
	defer stop()
	w := httptest.NewRecorder()
	middleware.PublicConfigRead(func(ctx context.Context) (*types.BaseResp, error) {
		deadline, ok := ctx.Deadline()
		require.True(t, ok)
		require.LessOrEqual(t, time.Until(deadline), 3*time.Second)
		stop()
		return &types.BaseResp{Code: 0}, nil
	})(w, httptest.NewRequestWithContext(parent, http.MethodPost, "/", nil))
	require.Equal(t, 503, w.Code)

	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("only an absent theme gets the default", func(mt *mtest.T) {
		s := &svc.ServiceContext{MongoClient: mt.Client, MongoDB: mt.DB}
		s.Config.Mongo.DbName = mt.DB.Name()
		mt.AddMockResponses(
			mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: "private error"}),
			mtest.CreateCursorResponse(0, "test.system_config", mtest.FirstBatch),
		)
		get := notify.ThemeConfigGetHandler(s)
		failed := invokeSetting(get, nil)
		require.Equal(mt, 500, failed.Code)
		require.Nil(mt, failed.Config)
		recovered := invokeSetting(get, nil)
		require.Zero(mt, recovered.Code)
		require.Equal(mt, "system", recovered.Config["theme"])
	})
}
