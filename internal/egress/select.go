package egress

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Candidate 可参与扫描出口的节点，Password 已解密。
type Candidate struct {
	NodeID, Name, Protocol, Host string
	Port                         int
	Username, Password           string
}

// NewRoute 把已解密凭据的节点变成任务可用的出口。
func NewRoute(c Candidate) *Route {
	u := &url.URL{Scheme: c.Protocol, Host: net.JoinHostPort(c.Host, strconv.Itoa(c.Port))}
	if c.Username != "" {
		u.User = url.UserPassword(c.Username, c.Password)
	}
	return &Route{NodeID: c.NodeID, Name: c.Name, URL: u}
}

// Selector 在节点间按轮询选择健康出口。
type Selector struct {
	next atomic.Uint64
}

// Pick 并发检查全部节点，按轮询顺序返回首个健康出口；全部不可用时返回错误，不退回直连。
func (s *Selector) Pick(ctx context.Context, nodes []Candidate) (*Route, error) {
	if len(nodes) == 0 {
		return nil, errors.New("没有可用的代理节点")
	}
	health := make([]error, len(nodes))
	var group sync.WaitGroup
	for i := range nodes {
		group.Add(1)
		go func() {
			defer group.Done()
			health[i] = NewRoute(nodes[i]).Check(ctx)
		}()
	}
	group.Wait()
	start := int(s.next.Load() % uint64(len(nodes)))
	for offset := range nodes {
		index := (start + offset) % len(nodes)
		if health[index] == nil {
			s.next.Store(uint64(index + 1))
			return NewRoute(nodes[index]), nil
		}
	}
	return nil, errors.New("没有可用的代理节点" + failures(health))
}

var kinds = []struct {
	kind  ErrorKind
	label string
}{{Unreachable, "不可达"}, {AuthRejected, "认证被拒"}, {Denied, "拒绝转发"}, {0, "其他"}}

func failures(health []error) string {
	count := map[ErrorKind]int{}
	for _, err := range health {
		var failure *Error
		if !errors.As(err, &failure) {
			failure = &Error{}
		}
		count[failure.Kind]++
	}
	var parts []string
	for _, k := range kinds {
		if count[k.kind] > 0 {
			parts = append(parts, k.label+" "+strconv.Itoa(count[k.kind]))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "：" + strings.Join(parts, "，")
}
