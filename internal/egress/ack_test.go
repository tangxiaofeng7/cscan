package egress

import (
	"context"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

const (
	forbidden  = "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n"
	badGateway = "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n"
	busy       = "HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\n\r\n"
	dropped    = ""
	stalled    = "stalled" // 一直不答复，与如实应答的代理等待丢包的目标时相同
)

const openPort, anotherOpenPort, closedPort = 443, 9000, 8080

// gateway 是不连接任何目标的 HTTP 代理，reply 决定对第 n 个（从 1 计）请求的答复。
type gateway struct {
	*egresstest.Proxy
	route *Route
	total atomic.Int32
}

func newGateway(t *testing.T, reply func(n int, host string, port int) string) *gateway {
	t.Helper()
	g := &gateway{Proxy: egresstest.NewHTTP(t, "", "")}
	g.Intercept(func(target string) func(net.Conn) {
		host, port := splitAddr(target)
		n := int(g.total.Add(1))
		return func(conn net.Conn) {
			if raw := reply(n, host, port); raw != stalled {
				answer(raw)(conn)
				return
			}
			_, _ = io.Copy(io.Discard, conn)
		}
	})
	g.route = testRoute("http", g.Address(), "", "")
	return g
}

func (g *gateway) probe(t *testing.T, host string, port int) (proven, accepted bool) {
	t.Helper()
	proven, err := g.route.ProbePort(context.Background(), host, port, Timeout)
	return proven, err == nil
}

// honestly 答复如实应答的代理对端口的应答：开放的端口连通，其余得到 refusal。
func honestly(refusal string) func(int, string, int) string {
	return func(_ int, _ string, port int) string {
		if port == openPort || port == anotherOpenPort {
			return established
		}
		return refusal
	}
}

// eagerExcept 答复抢先应答的代理对任何端口的应答，其中第 failing 个请求得到 reply。
func eagerExcept(reply string, failing ...int) func(int, string, int) string {
	return func(n int, _ string, _ int) string {
		if slices.Contains(failing, n) {
			return reply
		}
		return established
	}
}

// 代理先应答成功再去连接目标时，连接成功不能证明端口开放，必须能与如实应答的代理区分开。
func TestProbePort(t *testing.T) {
	_, open := splitAddr(egresstest.NewEcho(t))
	_, another := splitAddr(egresstest.NewEcho(t))
	_, closed := splitAddr(egresstest.ClosedAddr(t))
	probe := func(route *Route, port int) (bool, error) {
		return route.ProbePort(context.Background(), "127.0.0.1", port, Timeout)
	}
	for scheme, start := range map[string]func(testing.TB, string, string) *egresstest.Proxy{
		"http": egresstest.NewHTTP, "socks5": egresstest.NewSocks,
	} {
		t.Run(scheme, func(t *testing.T) {
			honest := start(t, "", "")
			route := testRoute(scheme, hostPort(honest.URL), "", "")
			proven, err := probe(route, open)
			require.NoError(t, err)
			require.True(t, proven)
			_, err = probe(route, closed)
			require.Error(t, err)
			before := len(honest.Requests())
			proven, err = probe(route, another)
			require.NoError(t, err)
			require.True(t, proven)
			require.Len(t, honest.Requests(), before+1, "每台主机只对照一次")

			eager := start(t, "", "")
			eager.AckBeforeDial()
			route = testRoute(scheme, hostPort(eager.URL), "", "")
			for _, port := range []int{closed, open, another} {
				proven, err = probe(route, port)
				require.NoError(t, err)
				require.False(t, proven)
			}
			require.Len(t, eager.Requests(), 2, "已知应答没有意义后不再连接")
		})
	}
	t.Run("without exit", func(t *testing.T) {
		proven, err := probe(nil, open)
		require.NoError(t, err)
		require.True(t, proven)
		_, err = probe(nil, closed)
		require.Error(t, err)
	})
}

// 连接失败的含义各代理不同，也可能只是代理一时繁忙或中断，都不能据此误判代理的应答是否可信。
func TestProbePortJudgesByComparison(t *testing.T) {
	eagerly := eagerExcept("")
	// outage 让代理在首次应答后的一段时间内对所有请求都给出 reply，其余时间照 usual 应答。
	outage := func(usual func(int, string, int) string, reply string, last time.Duration) func(int, string, int) string {
		var until atomic.Int64
		return func(n int, host string, port int) string {
			if until.CompareAndSwap(0, time.Now().Add(last).UnixNano()) || time.Now().UnixNano() > until.Load() {
				return usual(n, host, port)
			}
			return reply
		}
	}
	for name, tc := range map[string]struct {
		reply  func(n int, host string, port int) string
		proven bool
	}{
		"honest, refused as 502":                {honestly(badGateway), true},
		"honest, refused as 503":                {honestly(busy), true},
		"honest, refused by hanging up":         {honestly(dropped), true},
		"honest, target drops packets":          {honestly(stalled), true},
		"honest, out of order for 300ms":        {outage(honestly(badGateway), badGateway, 300*time.Millisecond), true},
		"eager, both first controls fail":       {eagerExcept(badGateway, 2, 3), false},
		"eager, three controls fail":            {eagerExcept(dropped, 2, 3, 5), false},
		"eager, out of order for 300ms":         {outage(eagerly, badGateway, 300*time.Millisecond), false},
		"eager, over its limit for a second":    {outage(eagerly, busy, time.Second), false},
		"eager, not answering for a second":     {outage(eagerly, stalled, time.Second), false},
		"eager, out of order for good":          {outage(eagerly, badGateway, time.Hour), false},
		"only some ports may be tunneled (403)": {honestly(forbidden), false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel() // 大多在等待，各用各的代理
			proven, accepted := newGateway(t, tc.reply).probe(t, "192.0.2.1", openPort)
			require.True(t, accepted)
			require.Equal(t, tc.proven, proven)
		})
	}
}

// 对照没有得出结论时，被代理拒绝的端口仍是关闭的，不能把整台主机都当作需要核实。
func TestProbePortKeepsRefusalsWithoutVerdict(t *testing.T) {
	g := newGateway(t, honestly(forbidden))
	proven, accepted := g.probe(t, "192.0.2.1", openPort)
	require.True(t, accepted)
	require.False(t, proven)
	_, accepted = g.probe(t, "192.0.2.1", closedPort)
	require.False(t, accepted)
}

// 抢先应答的代理没有连接目标，它的拒绝只说明自身繁忙，不能当作端口关闭；对照还在进行时要等到结论。
func TestProbePortDistrustsRefusalsOfEagerProxy(t *testing.T) {
	g := newGateway(t, func(_ int, _ string, port int) string {
		switch port {
		case openPort:
			return established
		case closedPort:
			return busy
		}
		time.Sleep(minControlWait / 2)
		return established
	})
	var group sync.WaitGroup
	group.Go(func() { _, _ = g.route.ProbePort(context.Background(), "192.0.2.1", openPort, Timeout) })
	time.Sleep(minControlWait / 4)
	proven, accepted := g.probe(t, "192.0.2.1", closedPort)
	require.True(t, accepted)
	require.False(t, proven)
	group.Wait()
}

// 限制连接频率的网关在每轮里恢复最久的总是最后的端口，轮次之间不停顿就会每轮只受理它，看起来像如实应答。
func TestProbePortSeesThroughRateLimit(t *testing.T) {
	var mu sync.Mutex
	var admitted time.Time
	proven, accepted := newGateway(t, func(int, string, int) string {
		time.Sleep(20 * time.Millisecond) // 网络往返
		mu.Lock()
		defer mu.Unlock()
		if time.Since(admitted) < 50*time.Millisecond {
			return busy
		}
		admitted = time.Now()
		return established
	}).probe(t, "192.0.2.1", openPort)
	require.True(t, accepted)
	require.False(t, proven)
}

// 逐台对照要花时间。代理对几台主机都如实应答后，每台只用一个对照，仍能发现应答所有端口的主机。
func TestProbePortLearnsFromHonestHosts(t *testing.T) {
	const filtered, acceptsAll = "192.0.2.100", "192.0.2.200"
	g := newGateway(t, func(n int, host string, port int) string {
		switch host {
		case acceptsAll:
			return established
		case filtered:
			return honestly(stalled)(n, host, port)
		}
		return honestly(badGateway)(n, host, port)
	})
	for n := range settledHosts {
		require.False(t, g.route.Trusted())
		proven, _ := g.probe(t, fmt.Sprintf("192.0.2.%d", n), openPort)
		require.True(t, proven)
	}
	require.True(t, g.route.Trusted())
	before, began := g.total.Load(), time.Now()
	proven, _ := g.probe(t, filtered, openPort)
	require.True(t, proven)
	require.Equal(t, before+2, g.total.Load())
	require.Less(t, time.Since(began), 2*minControlWait)
	proven, _ = g.probe(t, acceptsAll, openPort)
	require.False(t, proven)
}

// 有的主机前有 CDN 或防火墙，代为应答大片端口。这样的主机再多，也不能把如实应答的代理当作抢先应答。
func TestProbePortAllowsHostsAcceptingEverything(t *testing.T) {
	const shielded, usual = "198.51.100.%d", "192.0.2.%d"
	scan := func(hosts int) *gateway {
		g := newGateway(t, func(n int, host string, port int) string {
			if strings.HasPrefix(host, "198.51.100.") && port != closedPort {
				return established
			}
			return honestly(badGateway)(n, host, port)
		})
		for n := range hosts {
			proven, accepted := g.probe(t, fmt.Sprintf(shielded, n), openPort)
			require.True(t, accepted)
			require.False(t, proven)
		}
		_, accepted := g.probe(t, fmt.Sprintf(usual, 0), closedPort)
		require.False(t, accepted)
		return g
	}
	scan(5)
	g := scan(1)
	for n := range 2 {
		proven, _ := g.probe(t, fmt.Sprintf(usual, n), openPort)
		require.True(t, proven)
	}
	_, accepted := g.probe(t, fmt.Sprintf(shielded, 0), closedPort)
	require.False(t, accepted, "代理对多数主机如实应答，拒绝可以采信")
}

// 限流的网关可能接连两轮恰好只拒绝对照。它对别的主机抢先应答过，就要每一轮都一致才能采信。
func TestProbePortDoubtsGatewayKnownToBeEager(t *testing.T) {
	g := newGateway(t, eagerExcept(busy, 4, 5, 7, 8))
	for _, host := range []string{"192.0.2.1", "192.0.2.2"} {
		proven, accepted := g.probe(t, host, openPort)
		require.True(t, accepted)
		require.False(t, proven)
	}
}

// 许多代理限制并发连接，超出后的拒绝看起来与端口关闭无异，端口探测与对照都不能自己造成这种情况。
func TestProbePortLimitsConnections(t *testing.T) {
	proxy := egresstest.NewHTTP(t, "", "")
	var active, peak atomic.Int32
	proxy.Intercept(func(target string) func(net.Conn) {
		_, port := splitAddr(target)
		return func(conn net.Conn) {
			now := active.Add(1)
			for seen := peak.Load(); now > seen && !peak.CompareAndSwap(seen, now); seen = peak.Load() {
			}
			_ = conn.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
			_, _ = conn.Read(make([]byte, 1)) // 对方放弃等待时提前返回
			active.Add(-1)                    // 先于应答：对方收到应答后才会发起下一个连接
			answer(honestly(badGateway)(0, "", port))(conn)
		}
	})
	route := testRoute("http", proxy.Address(), "", "")
	var group sync.WaitGroup
	for n := range 60 {
		group.Go(func() {
			port := []int{openPort, anotherOpenPort, closedPort}[n%3]
			proven, err := route.ProbePort(context.Background(), fmt.Sprintf("192.0.2.%d", n/6), port, Timeout)
			if open := port != closedPort; proven != open || (err == nil) != open {
				t.Errorf("端口 %d：proven=%v err=%v", port, proven, err)
			}
		})
	}
	group.Wait()
	require.EqualValues(t, 5, peak.Load(), "与直连扫描相同")
	require.Empty(t, route.probes, "名额全部归还")
}

// 同一主机的其余端口等待对照结论时不能占着名额，否则其他主机的探测会跟着停下。
func TestProbePortWaitsWithoutSlot(t *testing.T) {
	g := newGateway(t, func(n int, host string, port int) string {
		if host == "192.0.2.1" && !slices.Contains(controlPorts[0][:], port) && !slices.Contains(controlPorts[1][:], port) {
			return established
		}
		if host == "192.0.2.1" {
			return stalled
		}
		return badGateway
	})
	var group sync.WaitGroup
	for port := range 2 * probeSlots {
		group.Go(func() {
			if proven, err := g.route.ProbePort(context.Background(), "192.0.2.1", 1+port, Timeout); !proven {
				t.Errorf("端口 %d 应为开放：%v", 1+port, err)
			}
		})
	}
	time.Sleep(minControlWait / 2)
	began := time.Now()
	_, accepted := g.probe(t, "192.0.2.2", closedPort)
	require.False(t, accepted)
	require.Less(t, time.Since(began), 2*minControlWait)
	group.Wait()
}

func TestProbePortStopsWithTask(t *testing.T) {
	g := newGateway(t, honestly(stalled))
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(minControlWait/2, cancel)
	began := time.Now()
	proven, err := g.route.ProbePort(ctx, "192.0.2.1", openPort, Timeout)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, proven)
	require.Less(t, time.Since(began), 2*minControlWait)

	_, err = g.route.ProbePort(ctx, "192.0.2.1", openPort, Timeout)
	require.Error(t, err)
	proven, _ = g.probe(t, "192.0.2.1", openPort)
	require.True(t, proven, "被中断的对照不留存")
}

// 代理不可用时端口没有结论，调用方要能与端口关闭区分开。
func TestProbePortReportsLostProxy(t *testing.T) {
	_, err := testRoute("socks5", egresstest.ClosedAddr(t), "", "").ProbePort(context.Background(), "192.0.2.1", openPort, Timeout)
	var failure *Error
	require.ErrorAs(t, err, &failure)
	require.Equal(t, Unreachable, failure.Kind)
}

func splitAddr(addr string) (host string, port int) {
	host, service, _ := net.SplitHostPort(addr)
	port, _ = strconv.Atoi(service)
	return host, port
}
