package notify

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestNotificationOutcome(t *testing.T) {
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	for _, tc := range []struct{ status, icon, title string }{
		{"SUCCESS", "✅", "扫描任务完成"},
		{"PARTIAL", "⚠️", "扫描任务部分完成"},
		{"FAILURE", "❌", "扫描任务失败"},
		{"", "⚠️", "扫描任务状态未确认"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			r := sampleResult()
			r.Status = tc.status
			check := func(name, body string) {
				t.Helper()
				if !strings.Contains(body, tc.title) || !strings.Contains(body, tc.icon) {
					t.Errorf("%s missing %q or %q", name, tc.title, tc.icon)
				}
				if tc.status != "SUCCESS" {
					for _, forbidden := range []string{"✅", "扫描任务完成", "已修复"} {
						if strings.Contains(body, forbidden) {
							t.Errorf("%s unexpectedly contains %q", name, forbidden)
						}
					}
				}
			}
			for _, template := range []string{"", MarkdownTemplate, "{{statusEmoji}} 扫描任务完成\n\n任务名称: {{taskName}}"} {
				check("template", FormatMessage(r, template))
			}
			if got := FormatMessage(r, "custom {{status}} / {{taskName}}"); got != "custom "+tc.status+" / "+r.TaskName {
				t.Error("changed custom template")
			}
			if title := cardTitle(r); !strings.Contains(title, "[严重]") || !strings.Contains(title, r.TaskName) {
				t.Error("lost card severity or name")
			}
			for _, p := range []Provider{
				NewTeamsProvider(TeamsConfig{WebhookURL: "http://fixture.invalid"}),
				NewGotifyProvider(GotifyConfig{ServerURL: "http://fixture.invalid", Token: "fixture"}),
				NewFeishuProvider(FeishuConfig{WebhookURL: "http://fixture.invalid"}),
				NewDingTalkProvider(DingTalkConfig{WebhookURL: "http://fixture.invalid"}),
				NewWeComProvider(WeComConfig{WebhookURL: "http://fixture.invalid"}),
			} {
				var payload string
				http.DefaultTransport = privacyTransport(func(req *http.Request) (*http.Response, error) {
					body, err := io.ReadAll(req.Body)
					payload = string(body)
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":0,"errcode":0}`))}, err
				})
				if err := p.Send(t.Context(), r); err != nil {
					t.Fatal(err)
				}
				check(p.Name(), payload)
				if p.Name() == "teams" && (!strings.Contains(payload, `"summary":"`+tc.title) || !strings.Contains(payload, `"activityTitle":"`+tc.title)) {
					t.Error("teams titles do not match outcome")
				}
				if p.Name() == "gotify" && !strings.Contains(payload, `"title":"`+tc.title) {
					t.Error("gotify title does not match outcome")
				}
			}
			if r.HighRiskInfo.FixedVulCount != 1 || !strings.Contains(FormatMessage(sampleResult(), ""), "已修复") {
				t.Error("lost confirmed counts or mutated shared results")
			}
		})
	}
}
