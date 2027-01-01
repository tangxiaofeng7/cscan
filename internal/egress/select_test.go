package egress

import (
	"context"
	"net/url"
	"strconv"
	"testing"

	"cscan/internal/egress/egresstest"

	"github.com/stretchr/testify/require"
)

func candidate(id, rawURL string) Candidate {
	u, err := url.Parse(rawURL)
	if err != nil {
		panic(err)
	}
	port, _ := strconv.Atoi(u.Port())
	node := Candidate{NodeID: id, Name: id, Protocol: u.Scheme, Host: u.Hostname(), Port: port}
	if u.User != nil {
		node.Username = u.User.Username()
		node.Password, _ = u.User.Password()
	}
	return node
}

func TestSelectorRotatesHealthyNodes(t *testing.T) {
	nodes := []Candidate{
		candidate("a", egresstest.NewHTTP(t, "", "").URL),
		candidate("b", egresstest.NewSocks(t, "", "").URL),
	}
	var selector Selector
	for _, want := range []string{"a", "b", "a", "b"} {
		route, err := selector.Pick(context.Background(), nodes)
		require.NoError(t, err)
		require.Equal(t, want, route.NodeID)
	}
}

func TestSelectorSkipsUnhealthyNodes(t *testing.T) {
	nodes := []Candidate{
		candidate("dead", "socks5://"+egresstest.ClosedAddr(t)),
		candidate("rejected", egresstest.NewHTTP(t, "office", "private-fixture").URL),
		candidate("alive", egresstest.NewHTTP(t, "", "").URL),
	}
	var selector Selector
	for range 2 {
		route, err := selector.Pick(context.Background(), nodes)
		require.NoError(t, err)
		require.Equal(t, "alive", route.NodeID)
	}
}

func TestSelectorRefusesWhenNoNodeIsHealthy(t *testing.T) {
	var selector Selector
	nodes := []Candidate{
		candidate("dead", "socks5://"+egresstest.ClosedAddr(t)),
		candidate("rejected", egresstest.NewHTTP(t, "office", "private-fixture").URL),
		candidate("not a proxy", "socks5://"+egresstest.NonProxy(t)),
	}
	route, err := selector.Pick(context.Background(), nodes)
	require.Nil(t, route)
	require.EqualError(t, err, "没有可用的代理节点：不可达 2，认证被拒 1")

	route, err = selector.Pick(context.Background(), nil)
	require.Nil(t, route)
	require.EqualError(t, err, "没有可用的代理节点")
}
