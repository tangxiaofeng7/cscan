package logic

import (
	"net/netip"
	"regexp"
	"strings"

	"cscan/internal/logprivacy"
	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

var proxyRegion = regexp.MustCompile(`^[A-Za-z]{2}$`)

func storedProxyError(message string) string {
	switch message {
	case "", "SOCKS4 仅支持登记", proxyCredentialLocked, "探测超时", "探测目标不可达", "代理认证被拒",
		"代理拒绝转发", "代理不可达", "代理检测超时", "代理检测失败":
		return message
	}
	return "代理检测失败"
}

func redactStoredLink(ip, region, message *string) {
	if addr, err := netip.ParseAddr(*ip); err != nil || addr.Zone() != "" {
		*ip = ""
	}
	if !proxyRegion.MatchString(*region) {
		*region = ""
	}
	*message = storedProxyError(*message)
}

// 缓存与历史记录仅展示固定错误文案。双链路摘要也必须能从安全文案还原。
func redactStoredStatus(ok bool, ip, region, message *string, domestic, overseas *model.ProxyCheckLink) {
	original := *message
	redactStoredLink(ip, region, message)
	for _, link := range []*model.ProxyCheckLink{domestic, overseas} {
		redactStoredLink(&link.ExitIP, &link.Region, &link.Error)
		if !link.OK && link.Error == "" {
			link.Error = "代理检测失败"
		}
	}
	if combined := nodeError(domestic.Error, overseas.Error); combined != "" && original == combined {
		*message = combined
	}
	if !ok && *message == "" {
		*message = "代理检测失败"
	}
}

func RedactProxyCheck(row *model.ProxyCheckRecord) {
	if strings.TrimSpace(row.NodeName) == "" || logprivacy.IsSensitive(row.NodeName) {
		row.NodeName = row.NodeID
	}
	redactStoredStatus(row.OK, &row.ExitIP, &row.Region, &row.Error, &row.Domestic, &row.Overseas)
}

// 节点名称必须唯一，脱敏后仍用本节点的 ID 区分。占位符仅在同一条记录中代表保留。
func proxyDisplay(value, id string) string {
	if logprivacy.IsSensitive(value) {
		return "[redacted] " + id
	}
	return value
}

func restoreProxyFields(node *model.ProxyNode, old model.ProxyNode) bool {
	restore := func(value *string, previous string) bool {
		if !strings.HasPrefix(*value, "[redacted] ") {
			// 新输入不能把凭据写入普通文本，也不能生成与提交内容不符的保存回执。
			return !logprivacy.IsSensitive(*value)
		}
		if node.ID == "" || node.ID != old.ID || proxyDisplay(previous, old.ID) != *value {
			return false
		}
		*value = previous
		return true
	}
	if strings.HasPrefix(node.Username, "[redacted] ") &&
		(node.Protocol != old.Protocol || node.Host != old.Host || node.Port != old.Port) {
		return false
	}
	return restore(&node.Name, old.Name) && restore(&node.Remark, old.Remark) && restore(&node.Username, old.Username)
}

func redactProxyChanges(changes []model.ProxyChange) {
	for i := range changes {
		change := &changes[i]
		switch change.Target {
		case "scan", "notify":
		default:
			kind, id, _ := strings.Cut(change.Target, ":")
			if _, err := primitive.ObjectIDFromHex(id); err != nil || (kind != "node" && kind != "subscription") {
				change.Target = ""
			}
		}
		switch change.Action {
		case "add", "update", "remove":
		default:
			change.Action = ""
		}
		change.Name = logprivacy.Text(change.Name)
		for key, pair := range change.Fields {
			if len(pair) != 2 {
				delete(change.Fields, key)
				continue
			}
			for j, value := range pair {
				safe, ok := proxyHistoryValue(key, value)
				if !ok {
					delete(change.Fields, key)
					break
				}
				pair[j] = safe
			}
		}
	}
}

func proxyHistoryValue(key string, value any) (any, bool) {
	switch key {
	case "password":
		if value != nil {
			return "set", true
		}
	case "port":
		switch value.(type) {
		case int, int32, int64:
			return value, true
		}
	case "enabled":
		if enabled, ok := value.(bool); ok {
			return enabled, true
		}
	case "name", "protocol", "host", "username", "remark", "node", "sourceType":
		if text, ok := value.(string); ok {
			return logprivacy.Text(text), true
		}
	case "nodes", "phases":
		switch values := value.(type) {
		case []string:
			out := make([]string, len(values))
			for i, text := range values {
				out[i] = logprivacy.Text(text)
			}
			return out, true
		case bson.A:
			return proxyHistoryValue(key, []any(values))
		case []any:
			out := make([]string, len(values))
			for i, val := range values {
				text, ok := val.(string)
				if !ok {
					return nil, false
				}
				out[i] = logprivacy.Text(text)
			}
			return out, true
		}
	default:
		return nil, false
	}
	return nil, value == nil
}
