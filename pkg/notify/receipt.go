package notify

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
)

// The response body may echo credentials. Only a bounded integer from the
// expected field can appear in an error, never a provider-supplied message.
type receiptError string

func (e receiptError) Error() string { return string(e) }

func TestFailureMessage(err error) string {
	if receipt, ok := err.(receiptError); ok {
		return receipt.Error()
	}
	return "测试失败，请检查通知配置"
}

func checkChannelReceipt(r io.Reader, provider string) error {
	const invalid = receiptError("通知渠道回执无效")
	const limit = 64 << 10
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return receiptError("通知渠道回执读取失败")
	}
	if len(body) > limit || !json.Valid(body) {
		return invalid
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return invalid
	}
	seen := make(map[string]bool, 2)
	code := 0
	accepted := false
	for dec.More() {
		token, err := dec.Token()
		if err != nil {
			return invalid
		}
		key, ok := token.(string)
		var value json.RawMessage
		if !ok || dec.Decode(&value) != nil {
			return invalid
		}
		if provider == "telegram" {
			if key == "ok" {
				if seen[key] || (string(value) != "true" && string(value) != "false") {
					return invalid
				}
				seen[key] = true
				accepted = string(value) == "true"
				continue
			}
			if key != "error_code" {
				continue
			}
		} else if provider == "feishu" {
			if key != "code" && key != "StatusCode" {
				continue
			}
		} else if key != "errcode" {
			continue
		}
		n, err := strconv.Atoi(string(value))
		if seen[key] || err != nil || n < -999999 || n > 999999 {
			return invalid
		}
		seen[key] = true
		if n != 0 {
			code = n
		}
	}
	if len(seen) == 0 || (provider == "telegram" && !seen["ok"]) {
		return invalid
	}
	if code != 0 {
		return receiptError("通知渠道拒绝请求（错误码 " + strconv.Itoa(code) + "）")
	}
	if provider == "telegram" && !accepted {
		return receiptError("通知渠道拒绝请求")
	}
	return nil
}
