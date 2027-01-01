package utils

import (
	"bytes"
	"errors"
	"net"
	"strings"
)

// BlacklistMatcher 黑名单匹配器
type BlacklistMatcher struct {
	domainPatterns []string     // 域名模式（支持通配符）
	ipAddresses    []net.IP     // 单个IP地址
	ipNetworks     []*net.IPNet // IP网段（CIDR）
	keywords       []string     // 关键词
}

// NewBlacklistMatcher 创建黑名单匹配器
func NewBlacklistMatcher(rules []string) *BlacklistMatcher {
	m := &BlacklistMatcher{}
	for _, rule := range rules {
		rule = strings.TrimSpace(rule)
		if rule == "" || strings.HasPrefix(rule, "#") {
			continue
		}
		m.addRule(rule)
	}
	return m
}

// addRule 添加规则
func (m *BlacklistMatcher) addRule(rule string) {
	// 检查是否为CIDR格式
	if strings.Contains(rule, "/") {
		_, ipNet, err := net.ParseCIDR(rule)
		if err == nil {
			m.ipNetworks = append(m.ipNetworks, ipNet)
			return
		}
	}

	// 检查是否为IP地址
	if ip := net.ParseIP(rule); ip != nil {
		m.ipAddresses = append(m.ipAddresses, ip)
		return
	}

	// 检查是否为域名模式（包含通配符或看起来像域名）
	if strings.Contains(rule, "*") || strings.Contains(rule, ".") {
		m.domainPatterns = append(m.domainPatterns, strings.ToLower(rule))
		return
	}

	// 其他作为关键词处理
	m.keywords = append(m.keywords, strings.ToLower(rule))
}

// IsBlacklisted 检查目标是否在黑名单中
// target 可以是域名、IP地址或URL
func (m *BlacklistMatcher) IsBlacklisted(target string) bool {
	if target == "" {
		return false
	}

	target = strings.TrimSpace(target)
	targetLower := strings.ToLower(target)

	// A CIDR or range target is in scope only if none of its addresses is blacklisted,
	// so check for overlap with every blacklisted network instead of the base address.
	if _, ipNet, err := net.ParseCIDR(target); err == nil && m.networkOverlaps(ipNet) {
		return true
	}
	if start, end, ok := parseIPv4Range(target); ok && m.rangeOverlaps(start, end) {
		return true
	}

	// 提取主机名（处理URL格式）
	host := extractHost(target)
	hostLower := strings.ToLower(host)

	// 检查IP地址
	if ip := net.ParseIP(host); ip != nil {
		if m.matchIP(ip) {
			return true
		}
	}

	// 检查域名模式
	if m.matchDomain(hostLower) {
		return true
	}

	// 检查关键词
	for _, keyword := range m.keywords {
		if strings.Contains(targetLower, keyword) {
			return true
		}
	}

	return false
}

// IsIPBlacklisted 检查IP是否在黑名单中
func (m *BlacklistMatcher) IsIPBlacklisted(ip string) bool {
	parsedIP := net.ParseIP(ip)
	if parsedIP == nil {
		return false
	}
	return m.matchIP(parsedIP)
}

// IsDomainBlacklisted 检查域名是否在黑名单中
func (m *BlacklistMatcher) IsDomainBlacklisted(domain string) bool {
	return m.matchDomain(strings.ToLower(domain))
}

// matchIP 匹配IP地址
func (m *BlacklistMatcher) matchIP(ip net.IP) bool {
	// 检查单个IP
	for _, blackIP := range m.ipAddresses {
		if blackIP.Equal(ip) {
			return true
		}
	}

	// 检查IP网段
	for _, ipNet := range m.ipNetworks {
		if ipNet.Contains(ip) {
			return true
		}
	}

	return false
}

// networkOverlaps reports whether target intersects any blacklisted network or address.
func (m *BlacklistMatcher) networkOverlaps(target *net.IPNet) bool {
	for _, ipNet := range m.ipNetworks {
		if ipNet.Contains(target.IP) || target.Contains(ipNet.IP) {
			return true
		}
	}
	for _, ip := range m.ipAddresses {
		if target.Contains(ip) {
			return true
		}
	}
	return false
}

// rangeOverlaps reports whether the IPv4 range [start, end] intersects any blacklisted rule.
func (m *BlacklistMatcher) rangeOverlaps(start, end net.IP) bool {
	for _, ipNet := range m.ipNetworks {
		if ipNet.Contains(start) || ipNet.Contains(end) {
			return true
		}
		if first, ok := ipv4NetworkFirst(ipNet); ok && ipRangeContains(start, end, first) {
			return true
		}
	}
	for _, ip := range m.ipAddresses {
		if ipRangeContains(start, end, ip) {
			return true
		}
	}
	return false
}

// parseIPv4Range parses the "a.b.c.d-e.f.g.h" target form into its inclusive bounds.
func parseIPv4Range(target string) (start, end net.IP, ok bool) {
	startText, endText, found := strings.Cut(target, "-")
	if !found {
		return nil, nil, false
	}
	start, end = net.ParseIP(strings.TrimSpace(startText)), net.ParseIP(strings.TrimSpace(endText))
	if start == nil || end == nil || start.To4() == nil || end.To4() == nil {
		return nil, nil, false
	}
	return start, end, true
}

// ipv4NetworkFirst returns the first address of an IPv4 network. A network is contiguous,
// so it overlaps a range when either range endpoint is inside it or its first address is
// inside the range.
func ipv4NetworkFirst(ipNet *net.IPNet) (net.IP, bool) {
	first := ipNet.IP.To4()
	if first == nil || len(ipNet.Mask) != net.IPv4len {
		return nil, false
	}
	return first, true
}

// ipRangeContains reports whether ip is an IPv4 address inside [start, end].
func ipRangeContains(start, end, ip net.IP) bool {
	ip4 := ip.To4()
	if ip4 == nil {
		return false
	}
	return bytes.Compare(ip4, start.To4()) >= 0 && bytes.Compare(ip4, end.To4()) <= 0
}

// matchDomain 匹配域名
func (m *BlacklistMatcher) matchDomain(domain string) bool {
	for _, pattern := range m.domainPatterns {
		if matchWildcard(pattern, domain) {
			return true
		}
	}
	return false
}

// matchWildcard 通配符匹配
// 支持 * 匹配任意字符，*.example.com 匹配所有子域名
func matchWildcard(pattern, target string) bool {
	// 精确匹配
	if pattern == target {
		return true
	}

	// 处理 *.domain.com 格式
	if strings.HasPrefix(pattern, "*.") {
		suffix := pattern[1:] // 保留 .domain.com
		// 匹配 .domain.com 结尾，或者精确匹配 domain.com
		if strings.HasSuffix(target, suffix) {
			return true
		}
		// 精确匹配去掉 *. 后的部分
		if target == pattern[2:] {
			return true
		}
	}

	// 处理 *keyword* 格式
	if strings.HasPrefix(pattern, "*") && strings.HasSuffix(pattern, "*") {
		keyword := pattern[1 : len(pattern)-1]
		if strings.Contains(target, keyword) {
			return true
		}
	}

	// 处理 keyword* 格式（前缀匹配）
	if strings.HasSuffix(pattern, "*") && !strings.HasPrefix(pattern, "*") {
		prefix := pattern[:len(pattern)-1]
		if strings.HasPrefix(target, prefix) {
			return true
		}
	}

	// 处理 *keyword 格式（后缀匹配）
	if strings.HasPrefix(pattern, "*") && !strings.HasSuffix(pattern, "*") {
		suffix := pattern[1:]
		if strings.HasSuffix(target, suffix) {
			return true
		}
	}

	return false
}

// extractHost 从URL或目标中提取主机名
func extractHost(target string) string {
	// 移除协议
	if idx := strings.Index(target, "://"); idx != -1 {
		target = target[idx+3:]
	}

	// 移除路径
	if idx := strings.Index(target, "/"); idx != -1 {
		target = target[:idx]
	}

	// 移除端口（但保留IPv6地址）
	if strings.HasPrefix(target, "[") {
		// IPv6格式 [::1]:8080
		if idx := strings.LastIndex(target, "]:"); idx != -1 {
			target = target[1:idx]
		} else if strings.HasSuffix(target, "]") {
			target = target[1 : len(target)-1]
		}
	} else {
		// IPv4或域名格式
		if idx := strings.LastIndex(target, ":"); idx != -1 {
			// 确保不是IPv6地址
			if !strings.Contains(target[:idx], ":") {
				target = target[:idx]
			}
		}
	}

	return target
}

// FilterTargets 过滤目标列表，返回不在黑名单中的目标
func (m *BlacklistMatcher) FilterTargets(targets []string) []string {
	var filtered []string
	for _, target := range targets {
		if !m.IsBlacklisted(target) {
			filtered = append(filtered, target)
		}
	}
	return filtered
}

// GetBlacklistedTargets 获取在黑名单中的目标
func (m *BlacklistMatcher) GetBlacklistedTargets(targets []string) []string {
	var blacklisted []string
	for _, target := range targets {
		if m.IsBlacklisted(target) {
			blacklisted = append(blacklisted, target)
		}
	}
	return blacklisted
}

// IsEmpty 检查黑名单是否为空
func (m *BlacklistMatcher) IsEmpty() bool {
	return len(m.domainPatterns) == 0 &&
		len(m.ipAddresses) == 0 &&
		len(m.ipNetworks) == 0 &&
		len(m.keywords) == 0
}

// RuleCount 返回规则数量
func (m *BlacklistMatcher) RuleCount() int {
	return len(m.domainPatterns) + len(m.ipAddresses) + len(m.ipNetworks) + len(m.keywords)
}

// NewExcludeHostsMatcher 从逗号分隔的排除目标字符串创建匹配器
// 支持 IP 地址和 CIDR 格式，如 "192.168.1.1,10.0.0.0/8"
func NewExcludeHostsMatcher(excludeHosts string) (*BlacklistMatcher, error) {
	if excludeHosts == "" {
		return nil, nil
	}

	rules := strings.Split(excludeHosts, ",")
	for i, part := range rules {
		rule := strings.TrimSpace(part)
		if !validBlacklistRule(rule) || strings.Contains(rule, "*") {
			return nil, errors.New("invalid excluded host")
		}
		rules[i] = rule
	}
	return NewBlacklistMatcher(rules), nil
}
