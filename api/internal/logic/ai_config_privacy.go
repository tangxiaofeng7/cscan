package logic

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"cscan/internal/model"
)

func aiRedaction(value string) bool {
	value = strings.TrimSpace(value)
	const marker = "[redacted]"
	if strings.EqualFold(value, "<redacted>") || strings.EqualFold(value, marker) {
		return true
	}
	if len(value) <= len(marker) || !strings.EqualFold(value[:len(marker)], marker) {
		return false
	}
	next, _ := utf8.DecodeRuneInString(value[len(marker):])
	return unicode.IsSpace(next)
}

// 服务地址和模型名会进入普通配置或页面，不能携带当前密钥或诊断信息。
func privateAIField(value, secret string) bool {
	key := strings.TrimSpace(secret)
	for depth := 0; ; depth++ {
		if !utf8.ValidString(value) || strings.IndexFunc(value, unicode.IsControl) >= 0 || strings.ContainsAny(value, "|<>") ||
			model.PrivateSetting(value) || aiRedaction(value) || invalidCredentialReplacement(value) ||
			(key != "" && strings.Contains(value, key)) {
			return true
		}
		if !strings.Contains(value, "%") {
			return false
		}
		if depth == 2 {
			return true
		}
		plain, err := url.PathUnescape(value)
		if err != nil {
			return true
		}
		value = plain
	}
}
