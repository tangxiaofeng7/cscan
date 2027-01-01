package logic

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"cscan/api/internal/svc"
	"cscan/internal/egress"
	"cscan/internal/egress/egresstest"
	"cscan/internal/model"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

func proxyStatusRedis(t *testing.T) *redis.Client {
	t.Helper()
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { rdb.Close() })
	return rdb
}

func addressParts(t *testing.T, addr string) (string, int) {
	t.Helper()
	host, service, err := net.SplitHostPort(addr)
	require.NoError(t, err)
	port, err := strconv.Atoi(service)
	require.NoError(t, err)
	return host, port
}

// storeProxyNodes 以给定节点替换配置。
func storeProxyNodes(ctx context.Context, db *mongo.Database, nodes ...model.ProxyNode) error {
	current, err := model.LoadProxyConfig(ctx, db)
	if err != nil {
		return err
	}
	_, err = model.SaveProxyConfig(ctx, db, model.ProxyConfig{Revision: current.Revision, Nodes: nodes}, nil)
	return err
}

// probeFixture 两条链路全部探测目标的本地替身，测试用它们替换默认目标，避免访问外网。
type probeFixture struct{ baidu, ipip, trace, fail string }

func newProbeFixture(t *testing.T) *probeFixture {
	t.Helper()
	serve := func(status int, body string) string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}))
		t.Cleanup(srv.Close)
		return srv.URL
	}
	return &probeFixture{
		baidu: serve(http.StatusOK, "<html>百度一下</html>"),
		ipip:  serve(http.StatusOK, "当前 IP：183.129.105.30  来自于：中国 浙江 杭州\n"),
		trace: serve(http.StatusOK, "ip=203.0.113.7\nloc=US\n"),
		fail:  serve(http.StatusInternalServerError, ""),
	}
}

// targets 国内链路经 baidu 判定可达、由 ipip.net 给出国内出口；海外链路由 Cloudflare trace 同时判定可达并给出海外出口。
func (f *probeFixture) targets() (egress.Targets, egress.Targets) {
	return egress.Targets{Liveness: []egress.Target{{URL: f.baidu, Status: http.StatusOK}}, Echo: []string{f.ipip}},
		egress.Targets{Liveness: []egress.Target{{URL: f.trace, Status: http.StatusOK, Echo: true}}}
}

// useProbeTargets 替换两条链路的探测目标，测试结束后恢复。
func useProbeTargets(t *testing.T, domestic, overseas egress.Targets) {
	t.Helper()
	previousDomestic, previousOverseas := egress.DomesticTargets, egress.OverseasTargets
	egress.DomesticTargets, egress.OverseasTargets = domestic, overseas
	t.Cleanup(func() { egress.DomesticTargets, egress.OverseasTargets = previousDomestic, previousOverseas })
}

func TestCheckProxyNodesMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	t.Setenv("CSCAN_PROXY_KEY", "")
	rdb := proxyStatusRedis(t)
	service := &svc.ServiceContext{MongoDB: db, RedisClient: rdb}
	service.Config.Redis.Pass = "shared-redis-fixture"
	passwords := model.NewProxyPasswords(service.Config.Redis.Pass)

	fixture := newProbeFixture(t)
	domestic, overseas := fixture.targets()
	useProbeTargets(t, domestic, overseas)
	plainProxy := egresstest.NewHTTP(t, "", "")
	officeProxy := egresstest.NewHTTP(t, "team", "private-fixture")
	host, plainPort := addressParts(t, plainProxy.Address())
	_, officePort := addressParts(t, officeProxy.Address())
	_, closedPort := addressParts(t, egresstest.ClosedAddr(t))
	plain := model.ProxyNode{ID: primitive.NewObjectID().Hex(), Name: "Office", Enabled: true, Protocol: "http", Host: host, Port: plainPort}
	dead := model.ProxyNode{ID: primitive.NewObjectID().Hex(), Name: "Dead", Enabled: false, Protocol: "socks5", Host: host, Port: closedPort}
	office := model.ProxyNode{ID: primitive.NewObjectID().Hex(), Name: "Team", Enabled: true, Protocol: "http", Host: host, Port: officePort, Username: "team"}
	require.NoError(t, passwords.SetPassword(&office, "private-fixture"))
	rejected := model.ProxyNode{ID: primitive.NewObjectID().Hex(), Name: "Rejected", Enabled: true, Protocol: "http", Host: host, Port: officePort, Username: "team"}
	require.NoError(t, passwords.SetPassword(&rejected, "wrong-fixture"))
	locked := model.ProxyNode{ID: primitive.NewObjectID().Hex(), Name: "Locked", Enabled: true, Protocol: "http", Host: host, Port: plainPort, Username: "team"}
	require.NoError(t, model.NewProxyPasswords("previous-redis-fixture").SetPassword(&locked, "private-fixture"))
	nodes := []model.ProxyNode{plain, dead, office, rejected, locked}
	require.NoError(t, storeProxyNodes(ctx, db, nodes...))

	before, err := GetProxyStatus(ctx, db, rdb)
	require.NoError(t, err)
	require.Equal(t, ProxyStatusPage{List: []ProxyStatus{}}, before)

	checked, err := CheckProxyNodes(ctx, service, ProxyStatusRequest{NodeIDs: []string{office.ID, plain.ID}})
	require.NoError(t, err)
	require.Len(t, checked.List, 2)
	for _, status := range checked.List {
		require.True(t, status.OK, "%s: %s", status.NodeID, status.Error)
		require.GreaterOrEqual(t, status.LatencyMS, int64(0))
		// 两条链路各给出本地区服务看到的出口，汇总字段取海外链路。
		require.Equal(t, model.ProxyCheckLink{OK: true, LatencyMS: status.Domestic.LatencyMS, ExitIP: "183.129.105.30", Region: "cn"}, status.Domestic)
		require.Equal(t, model.ProxyCheckLink{OK: true, LatencyMS: status.Overseas.LatencyMS, ExitIP: "203.0.113.7", Region: "us"}, status.Overseas)
		require.Equal(t, "203.0.113.7", status.ExitIP)
		require.Equal(t, "us", status.Region)
		require.False(t, status.CheckedAt.IsZero())
	}
	// 只有被检测的节点留有结果。
	stored, err := GetProxyStatus(ctx, db, rdb)
	require.NoError(t, err)
	require.ElementsMatch(t, checked.List, stored.List)

	all, err := CheckProxyNodes(ctx, service, ProxyStatusRequest{})
	require.NoError(t, err)
	byID := map[string]ProxyStatus{}
	for _, status := range all.List {
		byID[status.NodeID] = status
	}
	require.Len(t, byID, len(nodes))
	require.True(t, byID[plain.ID].OK)
	require.False(t, byID[dead.ID].OK)
	require.True(t, strings.HasPrefix(byID[dead.ID].Error, "代理不可达"), byID[dead.ID].Error)
	require.False(t, byID[rejected.ID].OK)
	require.True(t, strings.HasPrefix(byID[rejected.ID].Error, "代理认证被拒"), byID[rejected.ID].Error)
	require.False(t, byID[locked.ID].OK)
	require.Equal(t, proxyCredentialLocked, byID[locked.ID].Error)

	// 海外目标不可达时节点仍可用：结论与汇总出口都取自国内链路，海外链路说明原因。
	unreachable := "http://" + egresstest.ClosedAddr(t) + "/trace"
	useProbeTargets(t, domestic, egress.Targets{Liveness: []egress.Target{{URL: unreachable, Status: http.StatusOK, Echo: true}}})
	partial, err := CheckProxyNodes(ctx, service, ProxyStatusRequest{NodeIDs: []string{plain.ID}})
	require.NoError(t, err)
	require.Equal(t, ProxyStatus{NodeID: plain.ID, OK: true, LatencyMS: partial.List[0].Domestic.LatencyMS, ExitIP: "183.129.105.30", Region: "cn",
		Domestic: model.ProxyCheckLink{OK: true, LatencyMS: partial.List[0].Domestic.LatencyMS, ExitIP: "183.129.105.30", Region: "cn"},
		Overseas: model.ProxyCheckLink{Error: "代理拒绝转发"}, CheckedAt: partial.List[0].CheckedAt}, partial.List[0])

	// 两条链路都不可达时节点不可用，失败原因按链路合并。
	useProbeTargets(t, egress.Targets{Liveness: []egress.Target{{URL: unreachable, Status: http.StatusOK}}},
		egress.Targets{Liveness: []egress.Target{{URL: fixture.fail, Status: http.StatusOK, Echo: true}}})
	both, err := CheckProxyNodes(ctx, service, ProxyStatusRequest{NodeIDs: []string{plain.ID}})
	require.NoError(t, err)
	require.Equal(t, ProxyStatus{NodeID: plain.ID, Error: "国内：代理拒绝转发；海外：探测目标不可达",
		Domestic: model.ProxyCheckLink{Error: "代理拒绝转发"},
		Overseas: model.ProxyCheckLink{Error: "探测目标不可达"}, CheckedAt: both.List[0].CheckedAt}, both.List[0])

	// 密钥更换后原凭据解不开，检测结果如实说明而不是误报可用。
	service.Config.Redis.Pass = "different-redis-fixture"
	undecryptable, err := CheckProxyNodes(ctx, service, ProxyStatusRequest{NodeIDs: []string{office.ID}})
	require.NoError(t, err)
	require.False(t, undecryptable.List[0].OK)
	require.Equal(t, proxyCredentialLocked, undecryptable.List[0].Error)

	for _, ids := range [][]string{{plain.ID, "unknown"}, {plain.ID, plain.ID}} {
		_, err := CheckProxyNodes(ctx, service, ProxyStatusRequest{NodeIDs: ids})
		require.ErrorIs(t, err, ErrProxyInvalid)
	}
}

func TestProxyStatusRedactsErrors(t *testing.T) {
	private := errors.New("fixture-private")
	deadline := fmt.Errorf("wrapped: %w", context.DeadlineExceeded)
	for _, err := range []error{private, deadline, &egress.Error{Kind: egress.AuthRejected, Err: private},
		&egress.Error{Kind: egress.Unreachable, Err: private}, &egress.Error{Kind: egress.Denied, Err: private}} {
		require.NotEmpty(t, proxyErrorText(err))
		require.NotContains(t, proxyErrorText(err), "fixture-private")
		require.NotEmpty(t, linkErrorText(err))
		require.NotContains(t, linkErrorText(err), "fixture-private")
	}
	require.Empty(t, linkErrorText(nil))
	require.Equal(t, "代理检测超时", proxyErrorText(deadline))
	require.Equal(t, "探测超时", linkErrorText(deadline))
	require.Equal(t, "探测目标不可达", linkErrorText(private))
	require.Equal(t, "国内：探测目标不可达；海外：代理认证被拒", nodeError("探测目标不可达", "代理认证被拒"))
	require.Equal(t, "代理不可达", nodeError("代理不可达", "代理不可达"))
	require.Equal(t, "代理认证被拒", nodeError("", "代理认证被拒"))
}
