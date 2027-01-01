package notify

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
	"testing"

	"github.com/zeromicro/go-zero/core/logx"
)

const privacyMarker = "private-notify-fixture"

func checkDiagnostic(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), privacyMarker) || strings.Contains(err.Error(), "987654321098765432109876") {
		t.Error("diagnostic contains private fixture data")
	}
	if !strings.Contains(err.Error(), want) {
		t.Errorf("missing diagnostic %q", want)
	}
	if errors.Unwrap(err) != nil {
		t.Error("retained the original error")
	}
}

func TestNotifyPrivacyConfiguration(t *testing.T) {
	var logs bytes.Buffer
	previous := logx.Reset()
	logx.SetWriter(logx.NewWriter(&logs))
	t.Cleanup(func() {
		logx.Reset()
		if previous != nil {
			logx.SetWriter(previous)
		}
	})
	_, err := CreateProvider(privacyMarker, "{}", "")
	checkDiagnostic(t, err, "unknown provider type")
	for name := range providerFactories {
		_, err = CreateProvider(name, "[", "")
		checkDiagnostic(t, err, name)
	}
	configs := []ConfigItem{
		{Provider: privacyMarker, Status: "enable"},
		{Provider: "smtp", Status: "enable", Config: `{"port":987654321098765432109876}`},
	}
	service := NewNotifyService()
	checkDiagnostic(t, service.LoadConfigsFromDB(configs), "smtp")
	if !strings.Contains(logs.String(), "smtp") || strings.Contains(logs.String(), privacyMarker) ||
		strings.Contains(logs.String(), "987654321098765432109876") {
		t.Error("configuration logs lost the provider name or included private input")
	}
	configs = append(configs, ConfigItem{Provider: "webhook", Status: "enable", Config: "{}"})
	if err := service.LoadConfigsFromDB(configs); err != nil {
		t.Fatal("partial configuration success should be preserved")
	}
}

type privacyProvider struct {
	name string
	err  error
}

func (p privacyProvider) Name() string                              { return p.name }
func (p privacyProvider) Send(context.Context, *NotifyResult) error { return p.err }

func TestNotifyPrivacyAggregate(t *testing.T) {
	service := NewNotifyService()
	n := service.manager.notifier
	n.AddProvider(privacyProvider{privacyMarker, errors.New(privacyMarker)})
	n.AddProvider(privacyProvider{"smtp", &textproto.Error{Code: 535, Msg: privacyMarker}})
	n.AddProvider(privacyProvider{"webhook", httpStatusFailure(429)})
	err := service.SendTaskNotification(context.Background(), &NotifyResult{})
	checkDiagnostic(t, err, "smtp")
	checkDiagnostic(t, err, "webhook: HTTP request failed: 429")
	if diagnostic(err) != err.Error() {
		t.Error("service log lost the safe aggregate diagnostic")
	}
	if strings.Contains(strings.Join(service.manager.ChannelNames(), ","), privacyMarker) {
		t.Error("unknown provider name exposed in record metadata")
	}
	n.AddProvider(privacyProvider{name: "webhook"})
	if err := service.SendTaskNotification(context.Background(), &NotifyResult{}); err != nil {
		t.Fatal("partial delivery success should be preserved")
	}
}

func TestNotifyPrivacyTransportDiagnostics(t *testing.T) {
	// SMTP 只测试内存中的协议错误，不调用拨号或发送。
	const stage notifyError = "smtp authentication failed"
	checkDiagnostic(t, smtpFailure(stage, &textproto.Error{Code: 535, Msg: privacyMarker}), "smtp authentication failed: 535")
	checkDiagnostic(t, smtpFailure(stage, errors.New(privacyMarker)), string(stage))
	if smtpFailure(stage, nil) != nil {
		t.Fatal("successful SMTP finalization should still succeed")
	}
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		err := httpRequestFailure(&url.Error{Op: "POST", URL: privacyMarker, Err: cause})
		if err != cause {
			t.Fatal("context cause lost or transport details retained")
		}
	}
	if httpStatusFailure(998877).Error() != "HTTP request failed" {
		t.Fatal("unexpected nonstandard status value")
	}
}

type privacyTransport func(*http.Request) (*http.Response, error)

func (f privacyTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type privacyPayload struct{}

func (privacyPayload) MarshalJSON() ([]byte, error) { return nil, errors.New(privacyMarker) }

func TestNotifyPrivacyHTTP(t *testing.T) {
	// No fallback to a real transport. Every request ends in memory.
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	status := 403
	var response *strings.Reader
	http.DefaultTransport = privacyTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "notify.invalid" {
			t.Error("unexpected destination")
			return nil, errors.New("unexpected destination")
		}
		if status == 0 {
			return nil, errors.New(privacyMarker)
		}
		response = strings.NewReader(privacyMarker)
		return &http.Response{StatusCode: status, Status: privacyMarker, Body: io.NopCloser(response)}, nil
	})
	ctx := context.Background()
	url := "https://notify.invalid/" + privacyMarker + "?key=" + privacyMarker
	checkDiagnostic(t, postJSON(ctx, url, privacyPayload{}), "payload")
	for _, tc := range []struct {
		name string
		send func(string) error
	}{
		{"json", func(target string) error { return postJSON(ctx, target, struct{}{}) }},
		{"webhook", func(target string) error {
			provider := NewWebhookProvider(WebhookConfig{URL: target})
			return provider.Send(ctx, &NotifyResult{})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status = 403
			response = nil
			checkDiagnostic(t, tc.send(url), "403")
			if response == nil || response.Len() != len(privacyMarker) {
				t.Error("a rejected delivery must not wait for an unbounded response body")
			}
			status = 0
			checkDiagnostic(t, tc.send(url), "request failed")
			checkDiagnostic(t, tc.send("https://notify.invalid/"+privacyMarker+"%zz"), "invalid")
			status = 204
			if err := tc.send(url); err != nil {
				t.Error("success path changed")
			}
		})
	}
}
