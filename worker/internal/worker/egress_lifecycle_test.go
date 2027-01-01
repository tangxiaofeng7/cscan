package worker

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"

	"cscan/internal/egress/egresstest"
	"cscan/internal/model"
	"cscan/internal/scanner"
	"cscan/internal/scheduler"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

// lifecycleReport 是 Worker 发给 API 的一条任务上报，只保留决定任务结局的字段。
type lifecycleReport struct {
	path                 string
	state, phase, status string
	snapshot             string // 暂停快照
	progress             int
	completed            bool
}

func newLifecycleAPI(t *testing.T) (*httptest.Server, func() []lifecycleReport) {
	t.Helper()
	var mu sync.Mutex
	var reports []lifecycleReport
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		report := lifecycleReport{path: r.URL.Path}
		report.state, _ = body["state"].(string)
		report.phase, _ = body["phase"].(string)
		report.snapshot, _ = body["taskState"].(string)
		if progress, ok := body["progress"].(float64); ok {
			report.progress = int(progress)
		}
		report.completed, _ = body["isCompleted"].(bool)
		if result, ok := body["phaseResult"].(map[string]any); ok {
			report.status, _ = result["status"].(string)
		}
		mu.Lock()
		reports = append(reports, report)
		mu.Unlock()
		// 只有最终上报才关闭租约；中途关闭会让 Worker 取消任务。
		reply := `{"code":0,"success":true,"recorded":true}`
		if completed, _ := body["isCompleted"].(bool); completed {
			reply = `{"code":0,"success":true,"recorded":true,"leaseClosed":true}`
		}
		_, _ = w.Write([]byte(reply))
	}))
	t.Cleanup(srv.Close)
	return srv, func() []lifecycleReport {
		mu.Lock()
		defer mu.Unlock()
		return append([]lifecycleReport(nil), reports...)
	}
}

// runLifecycle 用真实的端口探测、指纹识别和 JS 扫描执行一个任务，返回 Worker 发给 API 的上报序列。
func runLifecycle(t *testing.T, db *mongo.Database, config string) []string {
	t.Helper()
	api, reports := newLifecycleAPI(t)
	w := newTestWorker(1)
	w.mongoDB = db
	w.httpClient = NewWorkerHTTPClient(api.URL, "", "test")
	w.scanners = map[string]scanner.Scanner{
		"portscan":    scanner.NewPortScanner(),
		"fingerprint": scanner.NewFingerprintScanner(),
		"jsfinder":    scanner.NewJSFinderScanner(),
	}
	w.progressByMain = map[string]*mainTaskProgressState{}
	w.proxyTraffic = newProxyTrafficLogger(func(rows []model.ProxyTrafficRecord) error {
		return model.RecordProxyTraffic(context.Background(), db, rows)
	})
	w.executeTask(&scheduler.TaskInfo{TaskId: primitive.NewObjectID().Hex(), Config: config, LeaseToken: "synthetic", DispatchGeneration: "local"})
	w.proxyTraffic.close()
	require.Equal(t, w.taskStarted, w.taskExecuted)
	var lines []string
	for _, r := range reports() {
		lines = append(lines, strings.Join([]string{r.path, r.state, r.phase, strconv.Itoa(r.progress),
			strconv.FormatBool(r.completed), r.status}, " "))
	}
	return lines
}

// takeTraffic 取走已落库的扫描流量，返回各条记录的请求方法。
func takeTraffic(t *testing.T, db *mongo.Database) []string {
	t.Helper()
	logs, err := model.ReadProxyTraffic(t.Context(), db)
	require.NoError(t, err)
	_, err = db.Collection("proxy_request_log").DeleteMany(t.Context(), bson.M{})
	require.NoError(t, err)
	methods := make([]string, len(logs.Items))
	for i, row := range logs.Items {
		methods[i] = row.Method
	}
	return methods
}

// relayedMethods 返回代理收到的各个请求的方法，不含与代理自身的握手。外部工具的请求不经过 Worker 的
// HTTP 客户端，但同样每个都要有一条扫描流量。
func relayedMethods(proxy *egresstest.Proxy, received []egresstest.Request) []string {
	var methods []string
	for _, request := range received {
		if request.Target != proxy.Address()+"/" {
			methods = append(methods, request.Method)
		}
	}
	return methods
}

// 出口只改变流量从哪里发出，不能改变任务如何收尾：同一目标直连与经代理执行时，上报序列必须一致。
func TestEgressKeepsTaskLifecycle(t *testing.T) {
	if _, err := exec.LookPath("httpx"); err != nil {
		t.Skip("httpx not installed")
	}
	db := egressDatabase(t)
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html><head><title>cscan</title></head><body><script src=\"/app.js\"></script></body></html>"))
	}))
	t.Cleanup(target.Close)
	_, service, _ := net.SplitHostPort(target.Listener.Addr().String())
	proxy := egresstest.NewHTTP(t, "team", "private-fixture")
	t.Setenv("CSCAN_PROXY_KEY", "")
	t.Setenv("CSCAN_REDIS_PASSWORD", "shared-redis-fixture")
	node := egressNode(t, proxy.Address(), "http", "private-fixture")
	for _, tc := range []struct {
		name, target, phases string
		reachesTarget        bool
	}{
		{"port probe, fingerprint and js scan", "127.0.0.1",
			`"portscan":{"enable":true,"tool":"tcp","ports":"` + service + `"},"fingerprint":{"enable":true},"jsfinder":{"enable":true}`, true},
		{"phases without assets", "http://" + target.Listener.Addr().String(),
			`"fingerprint":{"enable":true},"jsfinder":{"enable":true}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			config := `{"target":"` + tc.target + `",` + tc.phases + `}`
			saveProxyConfig(t, db, nil)
			direct := runLifecycle(t, db, config)
			// 对照必须自身走到收尾，否则“两种模式一致”没有意义。
			require.True(t, strings.HasSuffix(direct[len(direct)-1], " true COMPLETE"), strings.Join(direct, " | "))
			require.Empty(t, takeTraffic(t, db), "direct traffic stays out of the log")

			saveProxyConfig(t, db, routeFor(node), node)
			before := len(proxy.Requests())
			viaExit := runLifecycle(t, db, config)
			require.Equal(t, direct, viaExit)
			got := proxy.Requests()[before:]
			if tc.reachesTarget {
				// 端口探测走 CONNECT，指纹识别的 httpx 走转发请求，两者都必须经过出口。
				require.True(t, seen(got, "CONNECT", target.Listener.Addr().String()), "port probe: %v", got)
				require.True(t, seen(got, "GET", target.Listener.Addr().String()), "fingerprint: %v", got)
			}
			logged := relayedMethods(proxy, got)
			// 端口发现最先执行，它的端口探测与对照连接都不记入扫描流量。
			for len(logged) > 0 && logged[0] == http.MethodConnect {
				logged = logged[1:]
			}
			require.ElementsMatch(t, logged, takeTraffic(t, db))

			// 只勾选指纹识别时，端口探测与 JS 扫描直连，任务收尾仍与直连一致。
			selected := routeFor(node)
			selected.Phases = []string{"fingerprint"}
			saveProxyConfig(t, db, selected, node)
			before = len(proxy.Requests())
			mixed := runLifecycle(t, db, config)
			require.Equal(t, direct, mixed)
			got = proxy.Requests()[before:]
			if tc.reachesTarget {
				require.True(t, seen(got, "GET", target.Listener.Addr().String()), "fingerprint: %v", got)
				require.False(t, seen(got, "CONNECT", target.Listener.Addr().String()), "port probe: %v", got)
			}
			require.ElementsMatch(t, relayedMethods(proxy, got), takeTraffic(t, db))
		})
	}
}

// 代理不等连通就应答成功时，没有应答的端口若被当作开放，后续阶段会逐个空等到超时，任务迟迟不能结束。
func TestEagerExitStopsAtPortScan(t *testing.T) {
	db := egressDatabase(t)
	proxy := egresstest.NewSocks(t, "team", "private-fixture")
	proxy.AckBeforeDial()
	t.Setenv("CSCAN_PROXY_KEY", "")
	t.Setenv("CSCAN_REDIS_PASSWORD", "shared-redis-fixture")
	node := egressNode(t, proxy.Address(), "socks5", "private-fixture")
	saveProxyConfig(t, db, routeFor(node), node)
	_, closed, _ := net.SplitHostPort(egresstest.ClosedAddr(t))
	reports := strings.Join(runLifecycle(t, db, `{"target":"127.0.0.1","portscan":{"enable":true,"tool":"tcp","ports":"`+closed+`"},`+
		`"portidentify":{"enable":true},"fingerprint":{"enable":true}}`), "\n")
	for _, phase := range []string{"端口识别", "指纹识别"} {
		require.Regexp(t, phase+" .*"+string(scanner.PhaseSkippedNotApplicable), reports)
	}
}

func seen(reports []egresstest.Request, method, target string) bool {
	for _, r := range reports {
		if r.Method == method && strings.HasPrefix(r.Target, target) {
			return true
		}
	}
	return false
}

func routeFor(nodes ...model.ProxyNode) *model.ProxyScanRoute {
	ids := make([]string, len(nodes))
	for i, node := range nodes {
		ids[i] = node.ID
	}
	return &model.ProxyScanRoute{Enabled: true, NodeIDs: ids}
}
