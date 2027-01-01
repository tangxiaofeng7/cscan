package model

import (
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// ProxyLineIssue 不带原文，避免通过错误回执泄露密码。
type ProxyLineIssue struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

type ProxyImportSummary struct {
	Imported     int              `json:"imported"`
	Existed      int              `json:"existed"`
	Updated      int              `json:"updated"`
	Invalid      int              `json:"invalid"`
	InvalidLines []ProxyLineIssue `json:"invalidLines"`
}

type proxyEndpoint struct {
	protocol, host, username string
	port                     int
}

func endpoint(n ProxyNode) proxyEndpoint {
	host := n.Host
	if addr, err := netip.ParseAddr(host); err == nil {
		host = addr.String()
	}
	return proxyEndpoint{n.Protocol, host, n.Username, n.Port}
}

func parseProxyLine(line string) (ProxyNode, string, string) {
	if !strings.Contains(line, "://") {
		line = "http://" + line
	}
	// 先判定协议：VMess、Trojan 等链接的正文不是地址（标准 Base64 含 / 会被当作路径），不能报成地址无效。
	switch strings.ToLower(line[:strings.Index(line, "://")]) {
	case "http", "https", "socks5", "socks5h", "socks4":
	default:
		return ProxyNode{}, "", "unsupportedScheme"
	}
	u, err := url.Parse(line)
	if err != nil || u.Hostname() == "" || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") {
		return ProxyNode{}, "", "invalidAddress"
	}
	host, rawPort, err := net.SplitHostPort(u.Host)
	if err != nil || rawPort == "" || host != u.Hostname() {
		return ProxyNode{}, "", "invalidPort"
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil || port < 1 || port > 65535 {
		return ProxyNode{}, "", "invalidPort"
	}
	if strings.HasPrefix(u.Host, "[") && !strings.Contains(host, ":") {
		return ProxyNode{}, "", "invalidAddress"
	}
	node := ProxyNode{ID: primitive.NewObjectID().Hex(), Protocol: u.Scheme, Host: host, Port: port, Enabled: u.Scheme != "socks4"}
	var password string
	if u.User != nil {
		node.Username = u.User.Username()
		password, _ = u.User.Password()
		if node.Username == "" || node.Username != strings.TrimSpace(node.Username) ||
			!utf8.ValidString(node.Username+password) || strings.IndexFunc(password, unicode.IsControl) >= 0 ||
			strings.Contains(password, ",") || len(password) > 255 {
			return ProxyNode{}, "", "invalidCredentials"
		}
	}
	node.Normalize()
	node.Host = endpoint(node).host
	node.Name = net.JoinHostPort(node.Host, strconv.Itoa(port))
	if len(node.Name) > 64 {
		node.Name = node.Name[:50] + "…" + node.ID[16:]
	}
	// 清单常用 #name 片段为节点命名；片段有效时作为节点名，无效则退回地址名。
	if frag := strings.TrimSpace(u.Fragment); frag != "" &&
		utf8.ValidString(frag) && utf8.RuneCountInString(frag) <= 64 &&
		strings.IndexFunc(frag, unicode.IsControl) < 0 {
		node.Name = frag
	}
	if !node.valid() {
		return ProxyNode{}, "", "invalidAddress"
	}
	return node, password, ""
}

// ImportProxyLines 只更新节点清单，沿用现有 ID、备注、启停状态和出口设置。
// 同批第一条有效行优先。重复地址没有显式提供新密码时保留原凭据。
func (p ProxyPasswords) ImportProxyLines(existing []ProxyNode, content string) ([]ProxyNode, ProxyImportSummary, error) {
	out := ProxyImportSummary{InvalidLines: []ProxyLineIssue{}}
	nodes := append([]ProxyNode{}, existing...)
	index := make(map[proxyEndpoint]int, len(existing))
	names := make(map[string]bool, len(existing))
	for i, n := range nodes {
		k := endpoint(n)
		if _, found := index[k]; found {
			index[k] = -1 // 手动创建的同址节点可能不止一个，不能猜测要替换哪个密码。
		} else {
			index[k] = i
		}
		names[strings.ToLower(n.Name)] = true
	}
	seen := make(map[proxyEndpoint]bool)
	lineNo := 0
	reject := func(reason string) {
		out.Invalid++
		if len(out.InvalidLines) < 100 {
			out.InvalidLines = append(out.InvalidLines, ProxyLineIssue{Line: lineNo, Reason: reason})
		}
	}
	for raw := range strings.SplitSeq(strings.TrimPrefix(content, "\ufeff"), "\n") {
		lineNo++
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		node, password, issue := parseProxyLine(line)
		if issue != "" {
			reject(issue)
			continue
		}
		// 名称和用户名会明文保存。先拒绝敏感内容，避免重复项被当成凭据更新。
		if PrivateSetting(node.Name) || PrivateSetting(node.Username) ||
			strings.HasPrefix(node.Name, "[redacted] ") || strings.HasPrefix(node.Username, "[redacted] ") {
			reject("invalidCredentials")
			continue
		}
		key := endpoint(node)
		if seen[key] {
			out.Existed++
			continue
		}
		pos, found := index[key]
		if found && password != "" && pos < 0 {
			reject("ambiguous")
			continue
		}
		if found && pos >= 0 {
			node = nodes[pos]
		}
		if password != "" {
			if previous, err := p.Password(node); err != nil {
				reject("keyMismatch")
				continue
			} else if previous != password {
				if err := p.SetPassword(&node, password); err != nil {
					// 输入已经过逐行校验。加密失败时中止整批，避免只保存部分凭据。
					return nil, ProxyImportSummary{}, err
				}
				if found {
					out.Updated++
					nodes[pos] = node
				}
			}
		}
		seen[key] = true
		if found {
			out.Existed++
			continue
		}
		if names[strings.ToLower(node.Name)] {
			prefix := []rune(node.Name)
			node.Name = string(prefix[:min(len(prefix), 54)]) + " ·" + node.ID[16:]
			for names[strings.ToLower(node.Name)] {
				node.Name = node.ID + "-" + primitive.NewObjectID().Hex()
			}
		}
		names[strings.ToLower(node.Name)] = true
		nodes = append(nodes, node)
		out.Imported++
	}
	return nodes, out, nil
}
