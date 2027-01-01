package egress

import (
	"context"
	"net"
)

// Proxies 报告工具在此出口下是否经代理。naabu 与 dnsx 只支持 SOCKS5，其余工具没有代理能力。
func (r *Route) Proxies(binary string) bool {
	if r == nil {
		return false
	}
	switch binary {
	case "nuclei", "httpx", "subfinder", "ffuf", "feroxbuster":
		return true
	case "naabu", "dnsx":
		return isSocks(r.URL.Scheme)
	}
	return false
}

// Substitutes 报告工具在此出口下是否由进程内探测代替启动：没有代理能力的工具，以及协议不匹配的 naabu 与 dnsx。
func (r *Route) Substitutes(binary string) bool {
	if r == nil {
		return false
	}
	switch binary {
	case "masscan", "nmap", "fingerprintx", "ksubdomain":
		return true
	case "naabu", "dnsx":
		return !isSocks(r.URL.Scheme)
	}
	return false
}

// CanLaunch 报告工具在 ctx 的出口下能否直接启动：未设置出口时直连，否则要求工具能经该出口代理。
func CanLaunch(ctx context.Context, binary string) bool {
	route := FromContext(ctx)
	return route == nil || route.Proxies(binary)
}

// Args 返回让工具经该出口工作的命令行参数。参数含凭据，只能用于启动进程。
func (r *Route) Args(binary string) []string {
	if !r.Proxies(binary) {
		return nil
	}
	u := *r.URL
	if binary == "naabu" {
		// -dns-order p 让域名也经代理解析，不落入本地 DNS。
		args := []string{"-proxy", net.JoinHostPort(u.Hostname(), u.Port())}
		if password, ok := u.User.Password(); ok {
			args = append(args, "-proxy-auth", u.User.Username()+":"+password)
		}
		return append(args, "-dns-order", "p")
	}
	flag := "-proxy"
	switch binary {
	case "nuclei":
		u.Scheme = socksScheme(u.Scheme)
	case "ffuf":
		flag, u.Scheme = "-x", socksScheme(u.Scheme)
	case "feroxbuster":
		flag = "-p"
	}
	return []string{flag, u.String()}
}

// socksScheme nuclei 与 ffuf 不接受 socks5h；Go 对 socks5 同样由代理解析域名。
func socksScheme(scheme string) string {
	if scheme == "socks5h" {
		return "socks5"
	}
	return scheme
}
