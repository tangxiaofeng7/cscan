package utils

import (
	"net/netip"
	"strings"
	"unicode"
)

// BlacklistRuleError 只报告输入行号和固定分类，不向客户端回显规则。
type BlacklistRuleError struct {
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

// ParseBlacklistRules 校验整份配置。存在错误时不返回部分规则。
func ParseBlacklistRules(text string) ([]string, []BlacklistRuleError) {
	var rules []string
	var issues []BlacklistRuleError
	seen := make(map[string]bool)
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key := strings.ToLower(line)
		switch {
		case !validBlacklistRule(line):
			issues = append(issues, BlacklistRuleError{i + 1, "invalid"})
		case seen[key]:
			issues = append(issues, BlacklistRuleError{i + 1, "duplicate"})
		default:
			seen[key] = true
			rules = append(rules, line)
		}
	}
	if len(issues) > 0 {
		return nil, issues
	}
	return rules, nil
}

// 和匹配器的既有语法保持一致，形似地址的错误输入不能降级为关键词。
func validBlacklistRule(rule string) bool {
	if strings.Contains(rule, "/") {
		_, err := netip.ParsePrefix(rule)
		return err == nil
	}
	if strings.Contains(rule, ":") || (strings.Contains(rule, ".") && strings.Trim(rule, "0123456789.") == "") {
		addr, err := netip.ParseAddr(rule)
		return err == nil && addr.Zone() == ""
	}
	name := strings.TrimSuffix(strings.TrimPrefix(rule, "*"), "*")
	if strings.HasPrefix(rule, "*.") {
		name = rule[2:]
	}
	if strings.Contains(name, ".") && len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' {
				return false
			}
		}
	}
	return true
}
