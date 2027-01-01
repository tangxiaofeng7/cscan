package utils

import "strings"

// AppDisplayName 与页面 getTechName 一致，去掉末尾来源和版本，保留展示大小写。
func AppDisplayName(app string) string {
	name := strings.TrimSpace(app)
	if i := strings.LastIndex(name, "["); i >= 0 && strings.HasSuffix(name, "]") {
		name = strings.TrimSpace(name[:i])
	}
	if colon := strings.Index(name, ":"); colon > 0 {
		name = strings.TrimSpace(name[:colon])
	}
	return name
}

// NormalizeAppKey 用同一个比较键做资产去重和通知筛选。
func NormalizeAppKey(app string) string {
	return strings.ToLower(AppDisplayName(app))
}
