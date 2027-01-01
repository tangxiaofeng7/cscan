package notify

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"

	"github.com/zeromicro/go-zero/core/logx"
)

const receiptConfig = `{"webhookUrl":"https://notify.invalid/private-notify-fixture"}`

func TestNotifyChannelReceipt(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	for _, tc := range []struct {
		provider, body, want string
	}{
		{"feishu", `{"StatusCode":0,"code":0,"msg":"ok"}`, ""},
		{"feishu", `{"StatusCode":0}`, ""},
		{"feishu", `{"code":19021,"msg":"private-notify-fixture"}`, "19021"},
		{"feishu", `{"code":0,"StatusCode":19021}`, "19021"},
		{"feishu", `{"code":19021,"code":0}`, "回执"},
		{"dingtalk", `{"errcode":310000,"errmsg":"private-notify-fixture"}`, "310000"},
		{"dingtalk", `{"errcode":0}`, ""},
		{"wecom", `{"errcode":93000,"errmsg":"private-notify-fixture"}`, "93000"},
		{"wecom", `{"errcode":0}`, ""},
		{"wecom", `{"errcode":-1}`, "-1"},
		{"wecom", `{"errcode":null}`, "回执"},
		{"wecom", `{"errcode":"0"}`, "回执"},
		{"wecom", `{"errcode":987654321098765432109876}`, "回执"},
		{"wecom", `{"errcode":0} {}`, "回执"},
		{"wecom", `{"errcode":0,"msg":"` + strings.Repeat("x", 65536) + `"}`, "回执"},
		{"dingtalk", `{"code":0}`, "回执"},
		{"feishu", "", "回执"},
		{"feishu", "private-notify-fixture", "回执"},
		{"feishu", "read-error", "读取"},
		{"slack", "ok", ""},
		{"telegram", `{"ok":true,"result":{"message_id":1}}`, ""},
		{"telegram", `{"ok":false,"error_code":400,"description":"private-notify-fixture"}`, "400"},
		{"telegram", `{"ok":false}`, "拒绝"},
		{"telegram", `{"ok":true,"ok":false}`, "回执"},
		{"telegram", `{"ok":"true"}`, "回执"},
		{"telegram", `{"error_code":0}`, "回执"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			http.DefaultTransport = privacyTransport(func(*http.Request) (*http.Response, error) {
				var reader io.Reader = strings.NewReader(tc.body)
				if tc.body == "read-error" {
					reader = iotest.ErrReader(errors.New(privacyMarker))
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(reader)}, nil
			})
			config := receiptConfig
			if tc.provider == "telegram" {
				config = `{"botToken":"private-notify-fixture","chatId":"12345"}`
			}
			err := TestProvider(tc.provider, config, "")
			if tc.want != "" {
				checkDiagnostic(t, err, tc.want)
			} else if err != nil {
				t.Fatalf("valid response: %v", err)
			}
		})
	}
}

func TestNotifyChannelMixedLog(t *testing.T) {
	var logs bytes.Buffer
	original, previous := http.DefaultTransport, logx.Reset()
	t.Cleanup(func() { http.DefaultTransport = original; logx.SetWriter(previous) })
	logx.SetWriter(logx.NewWriter(&logs))
	var sent atomic.Int32
	http.DefaultTransport = privacyTransport(func(*http.Request) (*http.Response, error) {
		sent.Add(1)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":19021,"msg":"private-notify-fixture","errcode":0}`))}, nil
	})
	m := NewNotifyManager()
	if err := m.LoadConfigs([]ConfigItem{
		{Status: "enable", Provider: "wecom", Config: receiptConfig},
		{Status: "enable", Provider: "feishu", Config: receiptConfig},
	}); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	if err := m.Send(t.Context(), &NotifyResult{}); err != nil {
		t.Fatal(err)
	}
	if sent.Load() != 2 || !strings.Contains(logs.String(), "feishu") || !strings.Contains(logs.String(), "19021") ||
		strings.Contains(logs.String(), privacyMarker) || strings.Contains(logs.String(), "wecom") {
		t.Errorf("missing or unsafe failure log for %d deliveries", sent.Load())
	}
}
