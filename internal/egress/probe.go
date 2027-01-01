package egress

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// Target 可达性探测目标，应答状态码为 Status 即视为经出口可达；Echo 表示应答正文同时就是出口回显。
type Target struct {
	URL    string
	Status int
	Echo   bool
}

// Targets 一条链路的探测目标。国内出口未必能访问海外站点，反之亦然，因此可达性与出口信息都只以同一地区的服务为准。
// 列表按灾备顺序排列：Liveness 首个应答即判定可达并停止测活，Echo 只在尚无出口信息时依次尝试。
type Targets struct {
	Liveness []Target
	Echo     []string
}

var (
	// DomesticTargets 国内链路。
	DomesticTargets = Targets{
		Liveness: []Target{
			{URL: "https://www.baidu.com/", Status: http.StatusOK},
			{URL: "http://connect.rom.miui.com/generate_204", Status: http.StatusNoContent},
			{URL: "https://myip.ipip.net", Status: http.StatusOK, Echo: true},
		},
		Echo: []string{"https://myip.ipip.net", "https://ddns.oray.com/checkip"},
	}
	// OverseasTargets 海外链路。
	OverseasTargets = Targets{
		Liveness: []Target{
			{URL: "https://cloudflare.com/cdn-cgi/trace", Status: http.StatusOK, Echo: true},
			{URL: "https://api.ip.sb/geoip", Status: http.StatusOK, Echo: true},
		},
		Echo: []string{"https://api.ip.sb/geoip"},
	}
)

const (
	probeTimeout = 10 * time.Second
	probeBody    = 4096
)

// Link 一条链路（国内或海外）的探测结果；Err 说明探测目标不可达的原因，nil 表示可达。ExitIP 与 Region 取自回显服务的应答，缺失时为空。
type Link struct {
	OK        bool
	LatencyMS int64
	ExitIP    string
	Region    string
	Err       error
}

// ProbeResult 经出口分别访问国内与海外目标的探测结果。
type ProbeResult struct {
	Domestic Link
	Overseas Link
}

// Probe 先与代理握手确认它可达且接受凭据，再经出口并发探测国内与海外两条链路；仅代理自身不可用时返回错误。
func (r *Route) Probe(ctx context.Context) (ProbeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	if err := r.Check(ctx); err != nil {
		return ProbeResult{}, err
	}
	transport := &http.Transport{DialContext: r.DialContext, DisableKeepAlives: true, TLSHandshakeTimeout: Timeout}
	if proxyRoots != nil {
		transport.TLSClientConfig = &tls.Config{RootCAs: proxyRoots()}
	}
	defer transport.CloseIdleConnections()
	var result ProbeResult
	var group sync.WaitGroup
	for _, link := range []struct {
		targets Targets
		result  *Link
	}{{DomesticTargets, &result.Domestic}, {OverseasTargets, &result.Overseas}} {
		group.Add(1)
		go func() {
			defer group.Done()
			*link.result = probeLink(ctx, transport, link.targets)
		}()
	}
	group.Wait()
	return result, nil
}

// probeLink 依次访问链路的可达性目标，命中即止；之后只为取得出口信息访问回显服务，不重复测活。
func probeLink(ctx context.Context, transport *http.Transport, targets Targets) Link {
	var link Link
	for _, target := range targets.Liveness {
		started := time.Now()
		status, body, err := fetch(ctx, transport, target.URL)
		switch {
		case err != nil:
			link.Err = err
		case status != target.Status:
			link.Err = fmt.Errorf("探测目标返回 HTTP %d", status)
		default:
			link.OK, link.LatencyMS, link.Err = true, time.Since(started).Milliseconds(), nil
			if target.Echo {
				link.ExitIP, link.Region = parseEcho(body)
			}
		}
		if link.OK {
			break
		}
	}
	for _, url := range targets.Echo {
		if !link.OK || link.ExitIP != "" {
			break
		}
		if _, body, err := fetch(ctx, transport, url); err == nil {
			link.ExitIP, link.Region = parseEcho(body)
		}
	}
	return link
}

// fetch 经出口请求 url，返回状态码与至多 probeBody 字节的正文。
func fetch(ctx context.Context, transport *http.Transport, url string) (int, []byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, err
	}
	resp, err := transport.RoundTrip(request)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, probeBody))
	return resp.StatusCode, body, err
}

// parseEcho 从回显应答取出口 IP 与地区码，依次按 JSON（api.ip.sb）、逐行 key=value（Cloudflare trace）与纯文本（ipip.net、oray）解析。
// 应答来自代理对端，只采信合法的地址与两个字母的地区码。
func parseEcho(body []byte) (string, string) {
	var geo struct {
		IP          string `json:"ip"`
		CountryCode string `json:"country_code"`
	}
	if json.Unmarshal(body, &geo) == nil {
		return address(geo.IP), regionCode(geo.CountryCode)
	}
	text := string(body)
	fields := map[string]string{}
	for line := range strings.SplitSeq(text, "\n") {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			fields[key] = value
		}
	}
	if ip := address(fields["ip"]); ip != "" {
		return ip, regionCode(fields["loc"])
	}
	// 纯文本：取第一个合法地址；归属地以“中国”开头时记为 cn。
	for _, token := range strings.FieldsFunc(text, func(r rune) bool { return !isAddressRune(r) }) {
		if ip := address(token); ip != "" {
			region := ""
			if _, location, ok := strings.Cut(text, "来自于："); ok && strings.HasPrefix(location, "中国") {
				region = "cn"
			}
			return ip, region
		}
	}
	return "", ""
}

func isAddressRune(r rune) bool {
	return r == '.' || r == ':' || '0' <= r && r <= '9' || 'a' <= r && r <= 'f' || 'A' <= r && r <= 'F'
}

// address 返回合法地址的规范写法，非法或未指定地址时为空。
func address(value string) string {
	if ip, err := netip.ParseAddr(value); err == nil && !ip.IsUnspecified() {
		return ip.String()
	}
	return ""
}

// regionCode 只接受两个英文字母的地区码，并统一为小写。
func regionCode(value string) string {
	if len(value) != 2 {
		return ""
	}
	for i := range 2 {
		if c := value[i]; !('a' <= c && c <= 'z' || 'A' <= c && c <= 'Z') {
			return ""
		}
	}
	return strings.ToLower(value)
}
