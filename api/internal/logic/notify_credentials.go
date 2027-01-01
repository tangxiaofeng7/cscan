package logic

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strings"
	"unicode"

	"cscan/internal/jsonform"
	"cscan/internal/model"
	"cscan/pkg/notify"
)

// 无论 URL 中的令牌位于路径还是查询参数，都不允许把整串地址交给浏览器。
// 自定义请求头和正文也可能内嵌凭据。新增字段默认不公开。
var writeOnlyNotifyFields = map[string]bool{
	"password": true, "webhookUrl": true, "secret": true, "botToken": true,
	"token": true, "headers": true, "url": true, "bodyTemplate": true,
}

func publicNotifyText(s string) bool {
	return publicSettingText(s)
}

func publicNotifyTemplate(s string) bool {
	return !model.PrivateSetting(s) && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t'
	}) < 0
}

// An explicit sentinel keeps masked values distinguishable from an empty
// template or URL. It is never accepted as a replacement when saving.
func visibleNotifyText(value string, allowed bool) string {
	if !allowed {
		return "[redacted]"
	}
	return value
}

func visibleNotifyLabels(labels []string) []string {
	result := slices.Clone(labels)
	for i, label := range result {
		result[i] = visibleNotifyText(label, publicNotifyText(label))
	}
	return result
}

func publicNotifyURL(value string) bool {
	return publicNotifyText(value) && (value == "" || validServiceAddress(value))
}

func publicNotifyField(k string, v any) bool {
	switch k {
	case "server", "username", "fromAddress", "subject", "channel", "chatId", "parseMode", "method":
		s, ok := v.(string)
		return ok && publicNotifyText(s) && (k != "server" || !strings.ContainsAny(s, "@/?#"))
	case "serverUrl":
		s, ok := v.(string)
		return ok && publicNotifyURL(s)
	case "port", "priority":
		switch value := v.(type) {
		case float64:
			return true
		case string:
			return publicNotifyText(value)
		}
	case "useTLS", "skipVerify":
		_, ok := v.(bool)
		return ok
	case "toAddresses":
		switch value := v.(type) {
		case string:
			// 文本框允许逗号和换行分隔，逐项检查以免混入脱敏占位符。
			if model.PrivateSetting(value) {
				return false
			}
			for address := range strings.FieldsFuncSeq(value, func(r rune) bool { return r == ',' || r == '\r' || r == '\n' }) {
				if !publicNotifyText(address) {
					return false
				}
			}
			return true
		case []any:
			for _, a := range value {
				if address, ok := a.(string); !ok || !publicNotifyText(address) {
					return false
				}
			}
			return true
		}
	}
	return false
}

func notifyConfigView(raw string) (string, []string) {
	configured := make([]string, 0)
	cfg, ok := jsonform.Object(json.NewDecoder(strings.NewReader(raw)))
	if !ok {
		return "{}", configured
	}
	if headers, found := cfg["headers"]; found {
		// 历史请求头也可能是 JSON 文本。回显和启用前按实际使用时的规则校验。
		if notify.NormalizeChannelFields(map[string]any{"headers": headers}) != nil {
			return "{}", configured
		}
	}
	for k, v := range cfg {
		if publicNotifyField(k, v) {
			continue
		}
		if writeOnlyNotifyFields[k] && v != nil && v != "" {
			configured = append(configured, k)
		}
		delete(cfg, k)
	}
	sort.Strings(configured)
	data, _ := json.Marshal(cfg)
	return string(data), configured
}

func maskNotifyConfigSensitive(raw string) string {
	public, _ := notifyConfigView(raw)
	return public
}

var invalidNotifyConfig = errors.New("通知配置格式无效，请重新填写")

func notifyChannelStatus(provider, config, status string, clear []string) (string, error) {
	required := map[string]string{
		"smtp": "password", "gotify": "token", "telegram": "botToken", "webhook": "url",
		"feishu": "webhookUrl", "dingtalk": "webhookUrl", "wecom": "webhookUrl",
		"slack": "webhookUrl", "discord": "webhookUrl", "teams": "webhookUrl",
	}[provider]
	if required == "" || status == "disable" {
		return status, nil
	}
	if slices.Contains(clear, required) {
		return "disable", nil
	}
	_, configured := notifyConfigView(config)
	if !slices.Contains(configured, required) {
		return "", errors.New("请先填写渠道必需的地址或凭据，再启用通知")
	}
	return status, nil
}

// 仅在明确清除或替换时丢弃损坏的请求头对象。保留键名并重新严格校验
// 整份记录，避免忽略重复的 headers、目的地或其他配置项。
func discardStoredHeaders(raw string) (map[string]any, bool) {
	dec := json.NewDecoder(strings.NewReader(raw))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return nil, false
	}
	for dec.More() {
		key, err := dec.Token()
		var value json.RawMessage
		if err != nil || dec.Decode(&value) != nil {
			return nil, false
		}
		if key == "headers" {
			end := int(dec.InputOffset())
			rest := raw[:end-len(value)] + "null" + raw[end:]
			return jsonform.Object(json.NewDecoder(strings.NewReader(rest)))
		}
	}
	return nil, false
}

// 测试和保存使用同一合并规则。空值保留，显式清除与替换互斥。
// 修改目的地时必须重新输入或清除其余凭据，包括自定义请求头。
func mergeNotifyConfig(previous, input string, clear []string) (string, error) {
	patch, ok := jsonform.Object(json.NewDecoder(strings.NewReader(input)))
	if !ok {
		return "", invalidNotifyConfig
	}
	var old map[string]any
	if previous != "" {
		old, ok = jsonform.Object(json.NewDecoder(strings.NewReader(previous)))
		if !ok && (patch["headers"] != nil || slices.Contains(clear, "headers")) {
			old, ok = discardStoredHeaders(previous)
		}
		if !ok {
			return "", errors.New("无法解析已保存的通知配置，未复用凭据")
		}
	}
	result := make(map[string]any, len(old)+len(patch))
	for k, v := range old {
		result[k] = v
	}
	cleared := map[string]bool{}
	for _, k := range clear {
		if !writeOnlyNotifyFields[k] {
			return "", invalidNotifyConfig
		}
		cleared[k] = true
		delete(result, k)
	}
	supplied := map[string]bool{}
	for k, v := range patch {
		if writeOnlyNotifyFields[k] {
			if v == nil {
				continue
			}
			if s, ok := v.(string); ok {
				if strings.TrimSpace(s) == "" {
					continue
				}
				if strings.Contains(s, "****") {
					return "", errors.New("请勿提交掩码，请留空保留原值或输入新值")
				}
			} else if k != "headers" {
				return "", invalidNotifyConfig
			}
			if cleared[k] {
				return "", errors.New("不能同时清除和替换同一个凭据")
			}
			supplied[k] = true
		} else if !publicNotifyField(k, v) {
			return "", invalidNotifyConfig
		}
		result[k] = v
	}
	for _, k := range []string{"server", "port", "useTLS", "skipVerify", "username", "webhookUrl", "url", "serverUrl", "chatId", "channel"} {
		if k == "username" && old["server"] == nil {
			continue // Slack、Discord 等渠道的 username 仅是显示名称。
		}
		if reflect.DeepEqual(old[k], result[k]) {
			continue
		}
		for key, v := range old {
			if writeOnlyNotifyFields[key] && v != nil && v != "" && !supplied[key] && !cleared[key] {
				return "", errors.New("目标或连接设置已更改，请重新输入关联凭据或明确清除")
			}
		}
	}
	if err := notify.NormalizeChannelFields(result); err != nil {
		return "", invalidNotifyConfig
	}
	encoded, err := json.Marshal(result)
	if err != nil {
		return "", invalidNotifyConfig
	}
	return string(encoded), nil
}
