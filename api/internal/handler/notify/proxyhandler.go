package notify

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"

	"cscan/api/internal/logic"
	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/internal/jsonform"
	"cscan/pkg/response"
)

const maxProxyConfigBytes = logic.ProxyConfigMaxBytes

func ProxyConfigGetHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if readProxyBody[struct{}](w, r, true) == nil {
			return
		}
		snapshot, err := logic.GetProxyConfig(r.Context(), svcCtx.MongoDB)
		writeProxyConfig(w, snapshot, err)
	}
}

func ProxyConfigSaveHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var req logic.ProxyConfigRequest
		if !readProxyConfigWrite(w, r, &req) {
			response.StatusError(w, http.StatusBadRequest, "代理配置参数格式错误")
			return
		}
		snapshot, err := logic.SaveProxyConfig(r.Context(), svcCtx, req, proxyActor(r))
		writeProxyConfig(w, snapshot, err)
	}
}

// 省略可选字段有保留原值的语义。先排除重复键、大小写别名和显式 null，
// 再绑定到原请求类型，避免 JSON 解码时悄悄覆盖版本、凭据或配置。
func readProxyConfigWrite(w http.ResponseWriter, r *http.Request, req *logic.ProxyConfigRequest) bool {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxProxyConfigBytes))
	dec.UseNumber()
	fields, ok := jsonform.Object(dec)
	if !ok || !proxyWriteFields(fields, "revision", "nodes", "scanRoute") {
		return false
	}
	if raw, present := fields["nodes"]; present {
		nodes, ok := raw.([]any)
		if !ok {
			return false
		}
		for _, item := range nodes {
			node, ok := item.(map[string]any)
			if !ok || !proxyWriteFields(node, "id", "name", "protocol", "host", "port", "username",
				"enabled", "remark", "password", "clearPassword") {
				return false
			}
		}
	}
	if raw, present := fields["scanRoute"]; present {
		route, ok := raw.(map[string]any)
		if !ok || !proxyWriteFields(route, "enabled", "nodeIds", "phases") ||
			!jsonform.StringLists(route, "nodeIds", "phases") {
			return false
		}
	}
	body, err := json.Marshal(fields)
	return err == nil && json.Unmarshal(body, req) == nil
}

func proxyWriteFields(fields map[string]any, allowed ...string) bool {
	for key, value := range fields {
		if value == nil || !slices.Contains(allowed, key) {
			return false
		}
	}
	return true
}

func proxyActor(r *http.Request) logic.ProxyActor {
	ctx := r.Context()
	return logic.ProxyActor{ID: middleware.GetUserId(ctx), Name: middleware.GetUsername(ctx), IP: middleware.GetPeerIP(ctx)}
}

func readProxyBody[T any](w http.ResponseWriter, r *http.Request, allowEmpty bool) *T {
	w.Header().Set("Cache-Control", "no-store")
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxProxyConfigBytes))
	dec.DisallowUnknownFields()
	var req *T
	err := dec.Decode(&req)
	if allowEmpty && err == io.EOF {
		return new(T)
	}
	// 解析错误可能包含用户提交的凭据，仅返回固定提示。
	if err != nil || req == nil || dec.Decode(new(struct{})) != io.EOF {
		response.StatusError(w, http.StatusBadRequest, "代理配置参数格式错误")
		return nil
	}
	return req
}

func readProxyImport(w http.ResponseWriter, r *http.Request) (logic.ProxyImportRequest, bool) {
	var req logic.ProxyImportRequest
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || r.URL.RawQuery != "" || r.URL.ForceQuery {
		return req, false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxProxyConfigBytes))
	dec.UseNumber()
	fields, ok := jsonform.Object(dec)
	if !ok || len(fields) != 2 || !proxyWriteFields(fields, "revision", "content") {
		return req, false
	}
	number, ok := fields["revision"].(json.Number)
	if !ok {
		return req, false
	}
	revision, err := number.Int64()
	content, ok := fields["content"].(string)
	if err != nil || revision < 0 || !ok {
		return req, false
	}
	return logic.ProxyImportRequest{Revision: &revision, Content: content}, true
}

func ProxyImportHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		req, ok := readProxyImport(w, r)
		if !ok {
			response.StatusError(w, http.StatusBadRequest, "代理配置参数格式错误")
			return
		}
		result, err := logic.ImportProxies(r.Context(), svcCtx, req, proxyActor(r))
		writeProxyConfig(w, result, err)
	}
}

func writeProxyConfig(w http.ResponseWriter, snapshot any, err error) {
	switch {
	case err == nil:
		response.Success(w, snapshot)
	case errors.Is(err, logic.ErrProxyInvalid):
		response.StatusError(w, http.StatusBadRequest, "代理配置无效，请检查节点和出口设置")
	case errors.Is(err, logic.ErrProxyConflict):
		response.StatusError(w, http.StatusConflict, "代理配置已变更，请刷新后重试")
	case errors.Is(err, logic.ErrProxyPoolTooLarge):
		response.StatusError(w, http.StatusRequestEntityTooLarge, "导入后代理池配置超过 1 MiB，本次未保存")
	default:
		response.StatusError(w, http.StatusInternalServerError, "代理配置服务暂时不可用")
	}
}
