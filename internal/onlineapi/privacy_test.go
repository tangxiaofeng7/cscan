package onlineapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"testing/iotest"
)

type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestProviderErrorPrivacy(t *testing.T) {
	const marker = "fixture-private+/token"
	clients := map[string]func(http.RoundTripper) error{
		"fofa": func(rt http.RoundTripper) error {
			c := NewFofaClient(marker, "")
			c.client.Transport = rt
			_, err := c.Search(t.Context(), "fixture", 1, 1)
			return err
		},
		"hunter": func(rt http.RoundTripper) error {
			c := NewHunterClient(marker)
			c.client.Transport = rt
			_, err := c.Search(t.Context(), "fixture", 1, 1, "", "")
			return err
		},
		"quake": func(rt http.RoundTripper) error {
			c := NewQuakeClient(marker)
			c.client.Transport = rt
			_, err := c.Search(t.Context(), "fixture", 1, 1)
			return err
		},
	}
	for name, call := range clients {
		for _, tc := range []struct {
			name   string
			cause  error
			status int
			body   string
			want   string
		}{
			{"disconnect", io.EOF, 0, "", "请求"},
			{"dns", &net.DNSError{Name: marker, Err: "unknown"}, 0, "", "解析"},
			{"network timeout", &net.DNSError{Name: marker, IsTimeout: true}, 0, "", "超时"},
			{"timeout", fmt.Errorf("%s: %w", marker, context.DeadlineExceeded), 0, "", "超时"},
			{"cancel", fmt.Errorf("%s: %w", marker, context.Canceled), 0, "", "取消"},
			{"read", nil, 200, "", "读取"},
			{"http", nil, 503, `{"error":false,"code":200}`, "503"},
			{"invalid status", nil, 999, marker, "异常"},
			{"invalid json", nil, 200, marker, "解析"},
			{"rejected", nil, 200, `{"error":true,"code":403,"errmsg":"` + marker + `","message":"` + marker + `"}`, "拒绝"},
			{"success", nil, 200, map[string]string{"fofa": `{"error":false}`, "hunter": `{"code":200}`, "quake": `{"code":0}`}[name], ""},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				err := call(fixtureTransport(func(req *http.Request) (*http.Response, error) {
					if tc.cause != nil {
						return nil, tc.cause
					}
					var body io.Reader = strings.NewReader(tc.body)
					if tc.name == "read" {
						body = iotest.ErrReader(errors.New(marker))
					}
					return &http.Response{StatusCode: tc.status, Body: io.NopCloser(body)}, nil
				}))
				if tc.want == "" {
					if err != nil {
						t.Fatal("successful fixture was rejected")
					}
					return
				}
				if err == nil {
					t.Fatal("missing failure")
				}
				for cause := err; cause != nil; cause = errors.Unwrap(cause) {
					for _, private := range []string{marker, url.QueryEscape(marker), "https://", "api-key=", "key="} {
						if strings.Contains(cause.Error(), private) {
							t.Fatal("private request or response in error chain")
						}
					}
				}
				if !strings.Contains(err.Error(), tc.want) {
					t.Fatal("safe diagnostic did not describe the cause")
				}
				for _, sentinel := range []error{context.Canceled, context.DeadlineExceeded} {
					if errors.Is(tc.cause, sentinel) != errors.Is(err, sentinel) {
						t.Fatal("context classification changed")
					}
				}
			})
		}
	}
}

func TestProviderErrorCodePrivacy(t *testing.T) {
	reply := func(body string) fixtureTransport {
		return func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
	}
	f := NewFofaClient("fixture", "")
	f.client.Transport = reply(`{"error":true,"errmsg":"[45012] private-echo"}`)
	_, err := f.Search(t.Context(), "fixture", 1, 1)
	if err == nil || !strings.Contains(err.Error(), "45012") || strings.Contains(err.Error(), "private-echo") {
		t.Fatal("only the known rate-limit code may be retained")
	}
	q := NewQuakeClient("fixture")
	q.client.Transport = reply(`{"code":"private-echo"}`)
	_, err = q.Search(t.Context(), "fixture", 1, 1)
	if err == nil || strings.Contains(err.Error(), "private-echo") {
		t.Fatal("untrusted error code exposed")
	}
}
