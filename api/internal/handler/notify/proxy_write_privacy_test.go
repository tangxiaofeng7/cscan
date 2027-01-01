package notify

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/api/internal/logic"

	"github.com/stretchr/testify/require"
)

func TestProxyConfigWriteRejectsAmbiguity(t *testing.T) {
	// 服务为空，任何到达存储层的请求都会令测试失败。
	save := ProxyConfigSaveHandler(nil)
	const valid = `{"revision":0,"nodes":[]}`
	for _, tc := range []struct {
		name, query, body string
	}{
		{"query", "?token=fixture-private", valid},
		{"malformed query", "?revision=%zz", valid},
		{"duplicate revision", "", `{"revision":0,"revision":1,"nodes":[]}`},
		{"escaped duplicate", "", `{"revision":0,"nodes":[],"\u006eodes":[]}`},
		{"revision alias", "", `{"Revision":0,"nodes":[]}`},
		{"route alias", "", `{"revision":0,"nodes":[],"scanroute":{"nodeIds":[]}}`},
		{"null revision", "", `{"revision":null,"nodes":[]}`},
		{"null nodes", "", `{"revision":0,"nodes":null}`},
		{"null node", "", `{"revision":0,"nodes":[null]}`},
		{"node alias", "", `{"revision":0,"nodes":[{"ID":"x"}]}`},
		{"credential alias", "", `{"revision":0,"nodes":[{"Password":"fixture-private"}]}`},
		{"credential duplicate", "", `{"revision":0,"nodes":[{"password":"fixture-private","\u0070assword":""}]}`},
		{"credential collision", "", `{"revision":0,"nodes":[{"clearPassword":true,"ClearPassword":false}]}`},
		{"null credential", "", `{"revision":0,"nodes":[{"password":null}]}`},
		{"null flag", "", `{"revision":0,"nodes":[{"clearPassword":null}]}`},
		{"wrong scalar type", "", `{"revision":0,"nodes":[{"enabled":"false"}]}`},
		{"null route", "", `{"revision":0,"nodes":[],"scanRoute":null}`},
		{"route field alias", "", `{"revision":0,"nodes":[],"scanRoute":{"nodeIDs":[]}}`},
		{"duplicate selection", "", `{"revision":0,"nodes":[],"scanRoute":{"nodeIds":[],"nodeIds":[]}}`},
		{"null selection", "", `{"revision":0,"nodes":[],"scanRoute":{"nodeIds":null}}`},
		{"null member", "", `{"revision":0,"nodes":[],"scanRoute":{"nodeIds":[null]}}`},
		{"null optional list", "", `{"revision":0,"nodes":[],"scanRoute":{"nodeIds":[],"phases":null}}`},
		{"null list item", "", `{"revision":0,"nodes":[],"scanRoute":{"nodeIds":[],"phases":[null]}}`},
		{"trailing object", "", valid + `{"password":"fixture-private"}`},
		{"one byte over", "", valid + strings.Repeat(" ", maxProxyConfigBytes-len(valid)+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/api/v1/proxy/config/save"+tc.query, strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			save(w, r)
			require.Equal(t, http.StatusBadRequest, w.Code)
			require.Equal(t, "no-store", w.Result().Header.Get("Cache-Control"))
			require.JSONEq(t, `{"code":400,"msg":"代理配置参数格式错误"}`, w.Body.String())
		})
	}
}

func TestProxyImportBoundaries(t *testing.T) {
	const form = `{"revision":9007199254740993,"content":"# inert"}`
	payload := form + strings.Repeat(" ", maxProxyConfigBytes-len(form))
	parse := func(path, media, body string) (logic.ProxyImportRequest, bool) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Content-Type", media)
		return readProxyImport(httptest.NewRecorder(), req)
	}
	request, ok := parse("/", "application/json; charset=utf-8", payload)
	require.True(t, ok)
	require.NotNil(t, request.Revision)
	require.Equal(t, int64(9007199254740993), *request.Revision)
	require.Equal(t, "# inert", request.Content)
	for _, v := range []string{"1.2", "1e1", "9223372036854775808", "-1", "null"} {
		_, valid := parse("/", "application/json", strings.Replace(form, "9007199254740993", v, 1))
		require.False(t, valid)
	}
	for _, media := range []string{"", "text/plain", "application/json;bad"} {
		_, valid := parse("/", media, form)
		require.False(t, valid)
	}
	_, ok = parse("/?", "application/json", form)
	require.False(t, ok)
	proxyRequest(t, ProxyImportHandler(nil), payload+" ", http.StatusBadRequest)
}

func TestProxyConfigWritePreservesOptionalFields(t *testing.T) {
	parse := func(body string) logic.ProxyConfigRequest {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/proxy/config/save", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		var req logic.ProxyConfigRequest
		require.True(t, readProxyConfigWrite(httptest.NewRecorder(), r, &req))
		return req
	}
	const minimal = `{"revision":9007199254740993,"nodes":[]}`
	req := parse(minimal + strings.Repeat(" ", maxProxyConfigBytes-len(minimal)))
	require.NotNil(t, req.Revision)
	require.Equal(t, int64(9007199254740993), *req.Revision)
	require.NotNil(t, req.Nodes)
	require.Empty(t, req.Nodes)
	require.Nil(t, req.ScanRoute)

	req = parse(`{"revision":0,"nodes":[{"id":"0123456789abcdef01234567","name":"Office",
		"protocol":"http","host":"record.invalid","port":8080,"enabled":false}],
		"scanRoute":{"enabled":false,"nodeIds":[]}}`)
	require.Len(t, req.Nodes, 1)
	require.Equal(t, "Office", req.Nodes[0].Name)
	require.Empty(t, req.Nodes[0].Password)
	require.False(t, req.Nodes[0].ClearPassword)
	require.Equal(t, &logic.ProxyScanRouteEdit{NodeIDs: []string{}}, req.ScanRoute)

	req = parse(`{"revision":1,"nodes":[],"scanRoute":{"enabled":false,"nodeIds":[],"phases":[]}}`)
	require.Equal(t, &logic.ProxyScanRouteEdit{NodeIDs: []string{}, Phases: []string{}}, req.ScanRoute)
}
