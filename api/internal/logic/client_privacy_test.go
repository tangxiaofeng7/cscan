package logic

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

type privateReply struct {
	status int
	body   string
	err    error
}

func (r privateReply) RoundTrip(*http.Request) (*http.Response, error) {
	if r.err != nil {
		return nil, r.err
	}
	return &http.Response{StatusCode: r.status, Body: io.NopCloser(strings.NewReader(r.body))}, nil
}

func TestDisabledConfigReceiptMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	const platform = "private-fixture"
	l := NewOnlineAPILogic(ctx, &svc.ServiceContext{MongoDB: db})
	// A missing enabled record says nothing about a previously saved key.
	// Both cases must stop locally with the same public message.
	check := func() {
		t.Helper()
		s, err := l.Search(&types.OnlineSearchReq{Platform: platform})
		if err != nil || s == nil || s.Code != http.StatusNotFound {
			t.Fatal("expected an unavailable configuration")
		}
		i, err := l.ImportAll(&types.OnlineImportAllReq{Platform: platform}, &onlineImportTaskState{})
		if err != nil || i == nil || i.Code != http.StatusNotFound {
			t.Fatal("expected an unavailable configuration")
		}
		if s.Msg != "没有已启用的平台配置" || i.Msg != s.Msg {
			t.Error("missing or disabled configuration must not imply a missing key")
		}
	}
	check()
	_, err := db.Collection("api_config").InsertOne(ctx, bson.M{
		"platform": platform, "status": "disable", "key": "synthetic-marker",
	})
	if err != nil {
		t.Fatal(err)
	}
	check()
}

func TestProviderFailureMessages(t *testing.T) {
	for _, tc := range []struct {
		failure error
		want    string
	}{
		{context.Canceled, "第三方请求已取消"},
		{context.DeadlineExceeded, "第三方请求超时"},
		{errors.New("第三方域名解析失败"), "第三方域名解析失败"},
		{errors.New("第三方请求失败 (HTTP 500)"), "第三方请求失败 (HTTP 500)"},
		{errors.New("第三方请求失败 (HTTP 500)\nprivate"), "第三方请求失败"},
		{errors.New("第三方请求失败 (HTTP 600)"), "第三方请求失败"},
		{errors.New("第三方域名解析失败 https://private.invalid/"), "第三方请求失败"},
		{errors.New("synthetic-private-provider"), "第三方请求失败"},
	} {
		if onlineProviderFailure(tc.failure) != tc.want {
			t.Error("unexpected public provider diagnostic")
		}
	}
}

func TestOnlineAPIErrorPrivacy(t *testing.T) {
	const marker = "synthetic-private-provider"
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, platform := range []string{"fofa", "hunter", "quake"} {
		for name, failure := range map[string]error{
			"disconnect": io.EOF,
			"timeout":    context.DeadlineExceeded,
			"dns":        &net.DNSError{Name: marker, Err: "unavailable"},
		} {
			mt.Run(platform+"/"+name, func(mt *mtest.T) {
				http.DefaultTransport = privateReply{err: failure}
				row := bson.D{{Key: "platform", Value: platform}, {Key: "key", Value: marker}}
				mt.AddMockResponses(reportCursor("api_config", row), reportCursor("api_config", row))
				l := NewOnlineAPILogic(mt.Context(), &svc.ServiceContext{MongoDB: mt.DB})
				s, err := l.Search(&types.OnlineSearchReq{Platform: platform, Query: "fixture", Page: 1, PageSize: 1})
				if err != nil || s.Code != 500 {
					mt.Fatal("missing search error")
				}
				i, err := l.ImportAll(&types.OnlineImportAllReq{Platform: platform, Query: "fixture", PageSize: 1}, &onlineImportTaskState{})
				if err != nil || i.Code != 500 {
					mt.Fatal("missing import error")
				}
				for _, msg := range []string{s.Msg, i.Msg} {
					if msg == "" || strings.Contains(msg, marker) || strings.Contains(msg, "https://") {
						mt.Fatal("unsafe diagnostic surfaced to the caller")
					}
				}
			})
		}
	}
}

func TestNotifyChannelReceipt(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct{ provider, body, want string }{
		{"feishu", `{"code":19021,"msg":"private-fixture"}`, "19021"},
		{"dingtalk", `{"errcode":310000,"errmsg":"private-fixture"}`, "310000"},
		{"wecom", `{"errcode":93000,"errmsg":"private-fixture"}`, "93000"},
		{"wecom", `{}`, "回执"},
		{"wecom", `{"errcode":0}`, ""},
		{"feishu", `{"code":0}`, ""},
		{"dingtalk", `{"errcode":0}`, ""},
	} {
		mt.Run(tc.provider, func(mt *mtest.T) {
			mt.AddMockResponses(reportCursor("proxy_config"))
			l := NewNotifyConfigTestLogic(mt.Context(), &svc.ServiceContext{MongoDB: mt.DB})
			http.DefaultTransport = privateReply{status: 200, body: tc.body}
			r, err := l.NotifyConfigTest(&types.NotifyConfigTestReq{Provider: tc.provider, Config: `{"webhookUrl":"https://notify.invalid/private-fixture"}`})
			if err != nil || (r.Code == 0) != (tc.want == "") || !strings.Contains(r.Msg, tc.want) || strings.Contains(r.Msg, "private-fixture") {
				mt.Errorf("%s: expected safe test diagnostic %q, got %+v %v", tc.provider, tc.want, r, err)
			}
		})
	}
}

func TestClientPrivacyDiagnostics(t *testing.T) {
	const marker = "fictional-private-value"
	const rejected = `{"error":{"message":"` + marker + `"}}`
	var logs bytes.Buffer
	original := logx.Reset()
	defer logx.SetWriter(original)
	logx.SetWriter(logx.NewWriter(&logs))
	for _, tc := range []struct {
		name, protocol, diagnostic string
		reply                      privateReply
	}{
		{"rate limit", "", "429", privateReply{status: 429, body: marker}},
		{"upstream", "", "502", privateReply{status: 502, body: marker}},
		{"connection", "", "请求", privateReply{err: errors.New(marker)}},
		{"format", "", "解析", privateReply{status: 200, body: marker}},
		{"business", "", "OpenAI", privateReply{status: 200, body: rejected}},
		{"alternate", "anthropic", "Anthropic", privateReply{status: 200, body: rejected}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs.Reset()
			client := &http.Client{Transport: tc.reply}
			c := &AIClient{protocol: tc.protocol}
			result, retry, err := c.doChatRequest(context.Background(), client, "https://example.invalid/"+marker, nil, nil)
			if err == nil || result != "" || retry != (tc.reply.status == 429) || !strings.Contains(err.Error(), tc.diagnostic) {
				t.Fatal("unexpected diagnostic or retry state")
			}
			if strings.Contains(err.Error(), marker) || strings.Contains(logs.String(), marker) {
				t.Fatal("private value exposed in diagnostic")
			}
		})
	}
}
