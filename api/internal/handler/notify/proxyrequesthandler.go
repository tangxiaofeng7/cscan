package notify

import (
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/internal/logprivacy"
	"cscan/internal/model"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/core/logx"
)

type proxyRecorder struct {
	http.ResponseWriter
	status int
}

func (w *proxyRecorder) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

// LogProxyRequest 在角色授权后执行，记录静态路由名，忽略实际请求 URI。
func LogProxyRequest(s *svc.ServiceContext, path string, next http.HandlerFunc) http.HandlerFunc {
	key, ok := strings.CutPrefix(path, "/api/v1/proxy/")
	if !ok || key == "pool/request-logs" {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		wrapped := &proxyRecorder{ResponseWriter: w, status: http.StatusOK}
		next(wrapped, r)
		actor := proxyActor(r)
		row := model.ProxyRequestRecord{At: start.UTC(), Operation: key, Actor: actor.Name, IP: actor.IP,
			Status: wrapped.status, DurationMS: time.Since(start).Milliseconds()}
		redactProxyRequest(&row)
		if model.RecordProxyRequest(r.Context(), s.MongoDB, row) != nil {
			logx.Error("[Proxy] failed to record console request metadata")
		}
	}
}

func ProxyRequestsHandler(s *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		req := readProxyBody[struct {
			Kind string `json:"kind"`
		}](w, r, true)
		if req == nil {
			return
		}
		switch req.Kind {
		case "", "admin":
			rows, err := model.ReadProxyRequests(r.Context(), s.MongoDB)
			for i := range rows.Items {
				redactProxyRequest(&rows.Items[i])
			}
			writeProxyConfig(w, rows, err)
		case "checks":
			rows, err := model.ReadProxyChecks(r.Context(), s.MongoDB)
			rows.Items = slices.DeleteFunc(rows.Items, func(row model.ProxyCheckRecord) bool {
				return !proxyLogNodeID.MatchString(row.NodeID) || row.OK != (row.Domestic.OK || row.Overseas.OK) ||
					row.LatencyMS < 0 || row.Domestic.LatencyMS < 0 || row.Overseas.LatencyMS < 0
			})
			for i := range rows.Items {
				logic.RedactProxyCheck(&rows.Items[i])
			}
			writeProxyConfig(w, rows, err)
		case "traffic":
			rows, err := model.ReadProxyTraffic(r.Context(), s.MongoDB)
			rows.Items = slices.DeleteFunc(rows.Items, func(row model.ProxyTrafficRecord) bool {
				return !proxyLogNodeID.MatchString(row.NodeID)
			})
			for i := range rows.Items {
				redactProxyTraffic(&rows.Items[i])
			}
			writeProxyConfig(w, rows, err)
		default:
			response.StatusError(w, http.StatusBadRequest, "代理日志类型无效")
		}
	}
}

// 旧日志只展示静态操作名，绝不把请求 URI 当成操作名返回。
func redactProxyRequest(row *model.ProxyRequestRecord) {
	switch row.Operation {
	case "config/get", "config/save", "config/history", "import", "status/get", "status/check":
	default:
		row.Operation = ""
	}
	if utf8.RuneCountInString(row.Actor) > 64 || strings.IndexFunc(row.Actor, unicode.IsControl) >= 0 ||
		strings.ContainsAny(row.Actor, "/?#=&") || logprivacy.IsSensitive(row.Actor) {
		row.Actor = ""
	}
	if ip, err := netip.ParseAddr(row.IP); err == nil {
		row.IP = ip.Unmap().WithZone("").String()
	} else {
		row.IP = ""
	}
}

// 与 Worker 的流量日志和控制台的字段约束一致。不能把旧日志中的任意字符串
// 当作节点或任务标识，节点 ID 无效时也不能用它代替节点名称。
var (
	proxyLogNodeID   = regexp.MustCompile(`^[a-f0-9]{24}$`)
	proxyLogTaskID   = regexp.MustCompile(`^(?:[a-f0-9]{24}|[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12})(?:-[0-9]{1,10})?$`)
	proxyLogNodeName = regexp.MustCompile(`^[\pL\pN .:_·…()（）\[\]-]{1,64}$`)
)

func redactProxyTraffic(row *model.ProxyTrafficRecord) {
	if !proxyLogTaskID.MatchString(row.TaskID) {
		row.TaskID = ""
	}
	if !proxyLogNodeName.MatchString(row.NodeName) || logprivacy.IsSensitive(row.NodeName) {
		row.NodeName = row.NodeID
	}
	switch row.Method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions, http.MethodTrace, http.MethodConnect:
	default:
		row.Method = "OTHER"
	}
}
