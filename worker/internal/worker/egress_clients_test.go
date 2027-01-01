package worker

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"cscan/internal/egress"
	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

// egressRoute 返回经测试代理出站的出口。
func egressRoute(t *testing.T, proxy *egresstest.Proxy, name string) *egress.Route {
	t.Helper()
	host, service, _ := net.SplitHostPort(proxy.Address())
	port, _ := strconv.Atoi(service)
	return egress.NewRoute(egress.Candidate{NodeID: "node", Name: name, Protocol: "http", Host: host, Port: port})
}

// egressContext 返回经测试代理出站的上下文。
func egressContext(t *testing.T, proxy *egresstest.Proxy) context.Context {
	t.Helper()
	return egress.WithRoute(t.Context(), egressRoute(t, proxy, "Office"))
}

// seenBy 报告代理是否收到过发往指定目标的请求。
func seenBy(proxy *egresstest.Proxy, method, target string) bool {
	for _, request := range proxy.Requests() {
		if request.Method == method && strings.HasPrefix(request.Target, target) {
			return true
		}
	}
	return false
}

func originAddress(server *httptest.Server) string {
	_, service, _ := net.SplitHostPort(server.Listener.Addr().String())
	return net.JoinHostPort("127.0.0.1", service)
}

func TestFingerprintValidationClientsFollowEgress(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html><head><title>cscan</title></head><body>ok</body></html>"))
	}))
	t.Cleanup(origin.Close)
	w := newTestWorker(1)

	proxy := egresstest.NewHTTP(t, "", "")
	data, err := w.fetchFingerprintDataForValidate(egressContext(t, proxy), origin.URL)
	require.NoError(t, err)
	require.NotNil(t, data)
	require.True(t, seenBy(proxy, "GET", originAddress(origin)))

	proxy = egresstest.NewHTTP(t, "", "")
	resp, err := w.createValidateHttpClientForWorker(egressContext(t, proxy)).Get(origin.URL + "/probe")
	require.NoError(t, err)
	resp.Body.Close()
	require.True(t, seenBy(proxy, "GET", originAddress(origin)+"/probe"))
}
