package logprivacy

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLogPrivacy(t *testing.T) {
	const sample = "fictional-log-fixture"
	for _, message := range []string{
		"Connecting to MongoDB: " + sample,
		"MONGODB+SRV://mock:" + sample + "@local.invalid/db",
		"rediss://:" + sample + "@localhost", "CSCAN_WORKER_KEY=" + sample,
		"CSCAN_REDIS_PASS=" + sample, "X-Worker-Key: " + sample,
		"Invalid install key attempt: " + sample,
		"Authorization: Basic " + sample, "pRoXy-AuThOrIzAtIoN=Basic " + sample,
		"Cookie: sid=" + sample, "Set-Cookie: sid=" + sample, "sessionId=" + sample,
		"client_secret=" + sample + " with spaces",
		"apiKey=" + sample, "refreshToken=" + sample,
		"privateKey=" + sample, "https://mock:" + sample + "@example.invalid/path",
		"https://example.invalid/?access_token=" + sample,
		"https://example.invalid/?token=" + sample,
		"response: bearer " + sample, "安装密钥：" + sample,
		"debug: {\"credentials\":{\"password\":\"" + sample + "\"}}",
		"debug: {\\\"password\\\":\\\"" + sample + "\\\"}",
		"redirect=redis%3A%2F%2F" + sample, "request=client_secret%3D" + sample,
		"mongodb:\\/\\/" + sample, "pass\x1b[31mword\x1b[0m=" + sample,
		"before\n-----BEGIN PRIVATE KEY-----\n" + sample + "\n-----END PRIVATE KEY-----",
	} {
		if got := Text(message); got != Omitted || strings.Contains(got, sample) {
			t.Errorf("unredacted fixture %q", message)
		}
	}
	for _, public := range []string{"", "public data", "password updated", "public key validation complete",
		"duration=111ms", "authorization failed", "token_expired=true", "refreshTokenCount=5",
		"monkey=ok", "response status=401", "preview: https://example.invalid/user@example.invalid", Omitted} {
		if Text(public) != public {
			t.Errorf("lost ordinary text %q", public)
		}
	}
	for _, name := range []string{"password", "Secret", "accessToken", "  x-Worker-Key  ", "DB_PASSWORD", "cookie", "session_id", "api-key"} {
		if !SensitiveField(name) {
			t.Errorf("unrecognized credential field %q", name)
		}
	}
	for _, name := range []string{"key", "traceId", "account", "status", "token_count", "secretary", "role", "session_version"} {
		if SensitiveField(name) {
			t.Errorf("unexpectedly sensitive field %q", name)
		}
	}
}

// A command line whose credentials were already masked must stay readable.
func TestMaskedValuesKeepTheMessage(t *testing.T) {
	for _, message := range []string{
		`nuclei -target https://192.0.2.1 -header 'Authorization: <redacted>' -rate-limit 150`,
		`ffuf '--api-key=<redacted>' -H 'Cookie: <redacted>' -u http://192.0.2.1/FUZZ`,
		`httpx -u 'https://%3Credacted%3E@192.0.2.1/path?access_token=%3Credacted%3E&id=1'`,
		`https://192.0.2.1:8443/login?token=<redacted>&next=/home`,
		`dial http://<redacted>@192.0.2.9:8080/ failed`,
		`Proxy-Authorization: Basic <redacted>`,
		`{"content":"Authorization: \u003credacted\u003e"}`,
	} {
		if got := Text(message); got != message {
			t.Errorf("lost masked message %q", message)
		}
	}
	for _, message := range []string{
		"password=<redacted>SyntheticValue", "password=SyntheticValue token=<redacted>",
		"token=<redacted>&password=SyntheticValue", "Authorization: Bearer <redacted>.SyntheticValue",
		"https://<redacted>:SyntheticValue@192.0.2.1/", "password: redacted SyntheticValue",
	} {
		if Text(message) != Omitted {
			t.Errorf("retained credential next to a mask in %q", message)
		}
	}
}

func TestURLKeepsTheLocation(t *testing.T) {
	for raw, want := range map[string]string{
		"https://192.0.2.1:8443/login?next=/home":                     "https://192.0.2.1:8443/login?next=/home",
		"https://192.0.2.1/?b=2&token=SyntheticValue&a=1":             "https://192.0.2.1/?b=2&token=<redacted>&a=1",
		"https://192.0.2.1/?%74oken=SyntheticValue":                   "https://192.0.2.1/?%74oken=<redacted>",
		"https://mock:SyntheticValue@192.0.2.1:8443/a":                "https://192.0.2.1:8443/a",
		"https://192.0.2.1/?q=1&next=%3Fpassword%3DSyntheticValue":    "https://192.0.2.1/<redacted>",
		"https://192.0.2.1:8443/password=SyntheticValue#SyntheticTag": "https://192.0.2.1:8443/<redacted>",
		"192.0.2.1:22":            "192.0.2.1:22",
		"password=SyntheticValue": Omitted,
	} {
		if got := URL(raw); got != want {
			t.Errorf("URL(%q) = %q, want %q", raw, got, want)
		}
		if got := URL(raw); Text(got) != got {
			t.Errorf("URL(%q) would still be dropped: %q", raw, got)
		}
	}
}

func TestLegacyHeaderDiagnostics(t *testing.T) {
	for name, diagnostic := range map[string]string{
		"cookie field":       `checking cookies, keys=map[sid:], cookieStr="sid=private-fixture"`,
		"nested cookie":      `{"content":"cookieStr=\"sid=private-fixture\""}`,
		"matched cookie":     `header[Set-Cookie] MATCHED value="sid=private-fixture"`,
		"unmatched cookie":   `header[Cookie] value="sid=private-fixture" did NOT match pattern="public"`,
		"authorization":      `header[Authorization] MATCHED value="Basic private-fixture"`,
		"provider header":    `checking header[X-API-Key] pattern="private-fixture" against resp headers`,
		"quoted name":        `headers["Proxy-Authorization"]: Basic private-fixture`,
		"encoded header":     `header%5Bx-worker-key%5D%20value%3Dprivate-fixture`,
		"mask with suffix":   `header[Set-Cookie] value="<redacted>private-fixture"`,
		"mask then raw data": `cookieStr="<redacted>" header[Cookie] MATCHED value="sid=private-fixture"`,
	} {
		t.Run(name, func(t *testing.T) {
			if got := Text(diagnostic); got != Omitted || Text(got) != Omitted {
				t.Error("legacy credential diagnostic retained")
			}
		})
	}
	if !SensitiveField("cookieStr") {
		t.Error("structured cookie field was not protected")
	}
	for _, ordinary := range []string{
		`header[Server] MATCHED value="fixture"`, `header[Set-Cookie] MATCHED (existence)`,
		`header[Authorization-Count] value=2`, `cookieStrCount=3`, `cookieStructure=valid`,
		`cookieStr="<redacted>"`, `header[Authorization] MATCHED value="Basic <redacted>"`,
	} {
		if got := Text(ordinary); got != ordinary {
			t.Errorf("ordinary diagnostic suppressed: %q", ordinary)
		}
	}
}

func TestPlatformCredentialDiagnostics(t *testing.T) {
	for _, name := range []string{"CSCAN_AI_CONFIG_KEY", "CSCAN_PROXY_KEY", "AIConfigKey", "ProxyKey"} {
		if !SensitiveField(name) || Text(name+"=SyntheticValue") != Omitted ||
			Text("map[Name:"+name+" Value:SyntheticValue]") != Omitted {
			t.Errorf("platform key retained for %s", name)
		}
	}
	for _, prefix := range []string{"cscan_pat_", "cscan_mcp_"} {
		// Generated credentials have a 32-byte, unpadded base64url payload.
		token := prefix + strings.Repeat("a-B_", 10) + "xyA"
		for _, diagnostic := range []string{
			token, "error (" + token + ")", "path=/" + token + "/item",
			strings.Replace(token, "_", "%5F", 1),
			strings.Replace(token, "_", `\u005f`, 1),
		} {
			if Text(diagnostic) != Omitted {
				t.Errorf("unlabelled %s credential retained", prefix)
			}
		}
		if got := URL("https://" + token + ".invalid/path"); got != Omitted {
			t.Error("URL retained a sensitive hostname")
		}
		if got := URL("https://fixture.invalid/" + token); got != "https://fixture.invalid/<redacted>" {
			t.Error("URL did not preserve the public origin")
		}
	}
	for _, ordinary := range []string{
		"cscan_mcp_lab", "prefix=cscan_pat_XY", "prefix=cscan_mcp_a-",
		"ProxyKeyCount=0", "CSCAN_AI_CONFIG_KEY_SET=true", "configKey=public",
	} {
		if Text(ordinary) != ordinary {
			t.Errorf("ordinary metadata hidden %q", ordinary)
		}
	}
}

func TestLogPrivacyPrivateBlock(t *testing.T) {
	var block PrivateBlock
	for _, part := range []string{"-----BEGIN RSA PRIVATE KEY-----", "Proc-Type: 4,ENCRYPTED", "", "SyntheticContentOnly123==", "-----END RSA PRIVATE KEY-----"} {
		if !block.Contains(part) {
			t.Fatal("incomplete block redaction")
		}
	}
	if block.Contains("next") {
		t.Fatal("unexpected suppression after footer")
	}
	if !block.Contains("-----BEGIN PRIVATE KEY-----") || block.Contains("ordinary event details") || block.Contains("normal") {
		t.Fatal("unterminated block hid unrelated records")
	}
}

func TestLogPrivacyWebhookAndAttributes(t *testing.T) {
	for _, field := range []string{"WebhookURL", "webhook_url", "BODY-template", "bodyTemplate"} {
		if !SensitiveField(field) {
			t.Errorf("missed field %s", field)
		}
	}
	for i, text := range []string{
		"webhookUrl=https://example.invalid/demo", "body_template: synthetic",
		"https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=FICTIONAL",
		"https://oapi.dingtalk.com/robot/send?access_token=FICTIONAL",
		"https://open.feishu.cn/open-apis/bot/v2/hook/FICTIONAL",
		"https://open.larksuite.com/open-apis/bot/v2/hook/FICTIONAL",
		"https://hooks.slack.com/services/EXAMPLE/TEST/FICTIONAL",
		"https://discord.com/api/webhooks/123/FICTIONAL",
		"https://api.telegram.org/botFICTIONAL/sendMessage",
		`{"NaMe":"AccessToken","vAlUeS":["FICTIONAL"]}`,
		`audit: [{"VALUE":"FICTIONAL", "kEy":"X-API-Key"}]`,
		`{\"Name\":\"db_password\",\"VALUE\":\"FICTIONAL\"}`,
		`{"type":"WebHook","headers":{"X-Custom":"FICTIONAL"},"URL":"https://example.invalid"}`,
		`{"name":"WebHook","headers":{"X-Custom":"FICTIONAL"},"URL":"https://example.invalid"}`,
		"progress=40% request=client_secret%3DFICTIONAL %xx",
		"progress=40% redirect=redis%3A%2F%2FFICTIONAL",
	} {
		if Text(text) != Omitted {
			t.Errorf("sensitive synthetic case %d was retained", i)
		}
	}
	for _, text := range []string{
		`{"headers":{"mode":"local","key":"column","url":"https://example.invalid/status"}}`,
		`{"name":"mode","values":["local"]}`, `{"Key":"url","value":"https://example.invalid"}`,
		"webhook delivery completed", "bodyTemplateCount=2", "40% saved", "https://example.invalid/docs/webhooks",
	} {
		if Text(text) != text {
			t.Error("ordinary diagnostic suppressed")
		}
	}
}

func TestLogPrivacyColoredPrivateBlock(t *testing.T) {
	var block PrivateBlock
	for _, text := range []string{
		"-----BEGIN \x1b[31mRSA\x1b[0m PRIVATE KEY-----",
		"\x1b[34mProc-Type: 4,ENCRYPTED\x1b[0m",
		"\x1b[32mSyntheticBody123==\x1b[0m", "AnotherTestLine=",
		"-----END RSA PRI\x1b[0mVATE KEY-----",
	} {
		if !block.Contains(text) {
			t.Error("colored private block not fully hidden")
		}
	}
	if block.Contains("ordinary") {
		t.Error("colored footer left redaction open")
	}
}

func TestLogPrivacyPasswordAliases(t *testing.T) {
	for _, name := range []string{"Pass", "pwd", " WorkerKey ", "redisPass", "x-worker-key"} {
		if !SensitiveField(name) {
			t.Errorf("missed password or key field %q", name)
		}
	}
	for i, text := range []string{
		"{Redis:{Host:local Pass:fixture}}",
		"map[Pass:fixture Host:local]",
		"{\"redis\":{\"Pass\":\"fixture\"}}",
		"trace: {\"name\":\"Pass\",\"values\":[\"fixture\"]}",
		`{\"pwd\":\"fixture\"}`,
		"mysql://db.invalid/?pwd=fixture",
		"pass=fixture", "worker_key=fixture", "WorkerKey: fixture", "X-Worker-Key: fixture",
		"data=%7B%22Pass%22%3A%22fixture%22%7D",
	} {
		if Text(text) != Omitted {
			t.Errorf("synthetic diagnostic %d was retained", i)
		}
	}
	for _, ordinary := range []string{
		"--- PASS: TestExample (0.02s)", "PASS: all done", "status=PASS", "bypass=true",
		"compass: east", "passwordUpdated=true", "passed=10", "pwdChanged: false", "workerKeyCount=2",
	} {
		if Text(ordinary) != ordinary {
			t.Errorf("ordinary message hidden %q", ordinary)
		}
	}
	for _, name := range []string{"compass", "passed", "bypass", "workerKeyCount"} {
		if SensitiveField(name) {
			t.Errorf("ordinary field hidden %q", name)
		}
	}
}

func TestNestedDiagnosticPrivacy(t *testing.T) {
	const marker = "synthetic-field-321"
	fixtures := []string{
		`{"payload":{"\u0070ass\u0077ord":"synthetic-field-321"}}`,
		`{"payload":{"ap\u0069-key\u003a synthetic-field-321":true}}`,
		`{"payload":"{\"name\":\n \"X-API-Key\",\"values\":[\"synthetic-field-321\"]}"}`,
		`trace: {'Key':'X-API-Key', 'value': 'synthetic-field-321'}`,
		"event: {\n    'type': 'webhook',\r\n    'headers': {'X-Flag':'synthetic-field-321'}\n}",
		`{"payload":"Bearer\tsynthetic-field-321"}`,
		`{"payload":"{\u0022pwd\u0022:\u0022synthetic-field-321\u0022}"}`,
		`{"payload":"\u5bc6\u7801\uff1asynthetic-field-321"}`,
		`{"payload":"{\n  \"pwd\"\n   : \"synthetic-field-321\"\n}"}`,
		`{"name":"operator's token","value":"synthetic-field-321"}`,
		`{"name":"X-Worker-Key","value":"synthetic-field-321"}`,
		`{"key":"paſſword","value":"synthetic-field-321"}`,
	}
	for _, field := range []string{
		`{"name":"Authorization","value":"synthetic-field-321"}`,
		`{"Pass":"synthetic-field-321"}`,
		`{"type":"webhook","headers":{"X-Key":"synthetic-field-321"}}`,
	} {
		for depth := 1; depth <= 3; depth++ {
			wire, err := json.Marshal(map[string]string{"payload": field})
			if err != nil {
				t.Fatal(err)
			}
			field = string(wire)
			fixtures = append(fixtures, field)
		}
	}
	for i, text := range fixtures {
		if got := Text(text); got != Omitted || strings.Contains(got, marker) || Text(got) != got {
			t.Errorf("retained nested diagnostic %d", i)
		}
	}
	for _, public := range []string{
		Omitted, "event: {'name': 'phase', 'value':'complete'}", "worker completed\r\nstatus=PASS",
		`{"payload":"{\"name\":\n \"mode\",\"value\": \"local\"}"}`,
		`{"payload":"\u0070assword updated"}`, `{"payload":"\u0070asswordCount=1"}`,
		`{"payload":"C:\\new\\test"}`, `{"note":"operator's report", "value":"local"}`,
		`{"payload":"\u00zz"} malformed display`,
		`{'key':'authorization_count','value':'2'}`,
		`{"key":"phase","value":"token refreshed"}`,
		`{'name':'workerKeyCount','value':'9'}`,
		`{"payload":"-----BEGIN PUBLIC KEY-----"}`,
	} {
		if got := Text(public); got != public || Text(got) != public {
			t.Errorf("unexpectedly suppressed public diagnostic %q", public)
		}
	}
}

func TestMultilinePrivateBlockPrivacy(t *testing.T) {
	const begin = "-----BEGIN PRIVATE KEY-----"
	const end = "-----END PRIVATE KEY-----"
	var block PrivateBlock
	for i, frame := range []string{
		begin, "SyntheticPartA\r\nSyntheticPartB", "SyntheticPartC",
		end + "\n" + begin, "SyntheticPartD", "SyntheticPartE\n" + end,
	} {
		if !block.Contains(frame) {
			t.Errorf("retained frame %d", i)
		}
	}
	if block.Contains("ordinary audit event") {
		t.Error("suppression continued after footer")
	}
	if _, known := PreviousBlock("SyntheticPartA\nSyntheticPartB"); known {
		t.Error("multiline body wrongly terminated the backward search")
	}
	if prior, known := PreviousBlock("SyntheticPartA\nordinary audit event"); !known || prior.Contains("status") {
		t.Error("an unrelated event failed to close the previous block")
	}
	if !block.Contains(begin+"\rSyntheticA\r"+end) || block.Contains("status") {
		t.Error("misread a closed CR-delimited block")
	}
}

func TestLongDiagnosticPrivacy(t *testing.T) {
	const marker = "synthetic-field-321"
	const count = 8192
	fields := strings.Repeat(`{"name":"step","value":"local"},`, count)
	for i, text := range []string{
		"[" + fields + `{"name":"phase","value":"complete"}]`,
		strings.Repeat(`\u0061`, count) + `\u0070asswordCount=9`,
		strings.Repeat(`\`, count) + "trailing ordinary diagnostic",
		strings.Repeat("\r\n", count) + "status=PASS",
		strings.Repeat(`{\"name\":\"mode\",\"value\":\"read\"}`, count),
		strings.Repeat("operator's report: installed. ", count),
	} {
		if Text(text) != text {
			t.Errorf("suppressed long public fixture %d", i)
		}
	}
	for i, text := range []string{
		"[" + fields + `{"name":"Authorization","value":"` + marker + `"}]`,
		strings.Repeat(`\u0061`, count) + `\u0070assword=` + marker,
		"Pass" + strings.Repeat(" ", count) + ":" + marker,
		"Bearer" + strings.Repeat("\t", count) + marker,
		"{" + strings.Repeat(`\`, count) + `"pwd\": \"` + marker + `\"}`,
	} {
		if Text(text) != Omitted {
			t.Errorf("retained sensitive field in long fixture %d", i)
		}
	}
	var block PrivateBlock
	if block.Contains(strings.Repeat("\r\n", count)) ||
		!block.Contains("-----BEGIN PRIVATE KEY-----"+strings.Repeat("\r\n", count)+"SyntheticBody") ||
		!block.Contains("SyntheticContinuation") || !block.Contains("-----END PRIVATE KEY-----") || block.Contains("status") {
		t.Error("lost private block state across long delimiters")
	}
}

func BenchmarkDiagnosticPrivacy(b *testing.B) {
	for _, sample := range []struct{ name, pattern string }{
		{"Unicode", `\u0061`},
		{"Slashes", `\`},
		{"Nested", `{\"name\":\"phase\",\"value\":\"local\"},`},
		{"Public", `{"name":"phase","value":"local"},`},
		{"PublicKey", `{"key":"phase","value":"local"},`},
		{"Separators", "\r\n"},
		{"Apostrophe", "operator's report: complete. "},
	} {
		for label, size := range map[string]int{"64KiB": 64 << 10, "1MiB": 1 << 20} {
			text := strings.Repeat(sample.pattern, size/len(sample.pattern))
			b.Run(sample.name+"/"+label, func(b *testing.B) {
				b.ReportAllocs()
				b.SetBytes(int64(len(text)))
				var block PrivateBlock
				for i := 0; i < b.N; i++ {
					if block.Contains(text) || IsSensitive(text) {
						b.Fatal("ordinary fixture suppressed")
					}
				}
			})
		}
	}
}

func TestAdjacentPrivateBlockTransitions(t *testing.T) {
	const begin = "-----BEGIN PRIVATE KEY-----"
	const end = "-----END PRIVATE KEY-----"
	const next = "-----BEGIN RSA PRIVATE KEY-----"
	const finish = "-----END RSA PRIVATE KEY-----"
	for name, join := range map[string]string{
		"adjacent":        end + next,
		"same-line":       end + " " + next,
		"escaped-newline": end + `\n` + next,
		"colored":         end + "\x1b[31m-----begin rsa private key-----\x1b[0m",
		"three-markers":   begin + end + next,
		"separate-lines":  end + "\r\n" + next,
	} {
		t.Run(name, func(t *testing.T) {
			var stream, other PrivateBlock
			if !stream.Contains(begin+"\nSyntheticA") || !stream.Contains(join) {
				t.Fatal("retained a private boundary")
			}
			if !stream.Contains("SyntheticB\nSyntheticC") || !stream.Contains("SyntheticD") {
				t.Error("second private body not protected")
			}
			if other.Contains("SyntheticOther") || !stream.Contains(finish) || stream.Contains("status") {
				t.Error("block leaked beyond its footer or into another stream")
			}
			prior, known := PreviousBlock(join)
			if !known || !prior.Contains("SyntheticB") {
				t.Error("backward lookup lost the latest private boundary")
			}
		})
	}
	for _, line := range []string{begin + end, end + next + finish, begin + end + next + finish} {
		prior, known := PreviousBlock(line)
		if !known || prior.Contains("status") {
			t.Error("closed markers incorrectly suppressed a later event")
		}
	}
}

func TestQuotedAliasFolding(t *testing.T) {
	for _, name := range []string{"Pass", "paſſ", "paſs"} {
		if !SensitiveField(name) || Text(`{"`+name+`":"SyntheticValue"}`) != Omitted {
			t.Errorf("inconsistent classification for quoted alias %q", name)
		}
	}
	for _, line := range []string{"--- PASS: Test", "PASS: all done", `{"compaſſ":"east"}`} {
		if Text(line) != line {
			t.Error("ordinary public output omitted")
		}
	}
}

func TestFragmentedPrivateMarkers(t *testing.T) {
	const begin = "-----BEGIN PRIVATE KEY-----"
	const end = "-----END PRIVATE KEY-----"
	const next = "-----BEGIN RSA PRIVATE KEY-----"
	const finish = "-----END RSA PRIVATE KEY-----"
	const pair = end + next
	for cut := 1; cut < len(pair); cut++ {
		var block PrivateBlock
		block.Contains(begin + "\nSyntheticFirst\n")
		block.Contains(pair[:cut])
		block.Contains(pair[cut:])
		if !block.Contains("SyntheticNext") {
			t.Errorf("second body exposed at cut %d", cut)
		}
		if !block.Contains(finish) || block.Contains("status") {
			t.Errorf("footer did not restore public output at cut %d", cut)
		}
	}
	for _, kind := range []string{"", "RSA ", "EC ", "DSA ", "OPENSSH ", "ENCRYPTED "} {
		var block, other PrivateBlock
		for _, ch := range "-----BEGIN " + kind + "PRIVATE KEY-----" {
			block.Contains(string(ch))
		}
		if !block.Contains("SyntheticFrame") || other.Contains("ordinary") {
			t.Errorf("fragmented header failed for %q", kind)
		}
		for _, ch := range "-----END " + kind + "PRIVATE KEY-----" {
			block.Contains(string(ch))
		}
		if block.Contains("status") {
			t.Errorf("fragmented footer failed for %q", kind)
		}
	}
	var block PrivateBlock
	for _, piece := range []string{"-----BEGIN", " status: normal", "-", "ordinary", "-----BEGIN PRI\n", "VATE KEY-----", "status"} {
		if block.Contains(piece) {
			t.Error("partial delimiter suppressed an unrelated event")
		}
	}
}

func TestPrivateBlockWithLogPrefixes(t *testing.T) {
	const begin = "-----BEGIN PRIVATE KEY-----"
	const finish = "-----END PRIVATE KEY-----"
	for _, prefix := range []string{
		"[INFO] ", "[WARN] ", "\x1b[32m[DEBUG]\x1b[0m ",
		"2026/01/02 03:04:05 ", "2026-01-02T03:04:05.123Z [INFO] ",
		"2026-01-02 03:04:05+08:00 [ERROR] ",
		"[ERROR] 2026-01-02T03:04:05.123Z ", "[INFO] 2026/01/02 03:04:05 ",
	} {
		var block PrivateBlock
		if block.Contains(prefix + "SyntheticTestOnly==") {
			t.Error("prefixed ordinary event suppressed before a block")
		}
		for _, line := range []string{begin, "Proc-Type: 4,ENCRYPTED", "DEK-Info: synthetic", "", "SyntheticBodyOnly==", finish} {
			if !block.Contains(prefix + line) {
				t.Errorf("private block interrupted after prefix %q", prefix)
			}
		}
		if block.Contains(prefix + "normal") {
			t.Error("suppression continued after the footer")
		}
		if _, known := PreviousBlock(prefix + "SyntheticBodyOnly=="); known {
			t.Error("a prefixed body should not terminate the backward search")
		}
		block.Contains(prefix + begin)
		if block.Contains(prefix+"ordinary audit event") || block.Contains("status") {
			t.Error("unrelated message did not end an unterminated block")
		}
	}
	var block PrivateBlock
	block.Contains(begin)
	if block.Contains("[project] ready") || block.Contains("[INFO] ordinary event") {
		t.Error("unrecognized prefix extended a private block")
	}
}

func TestEscapedPrivateBlock(t *testing.T) {
	for i, space := range []string{"%20", "\\u0020", "%2520", "\\u002520", "%5Cu0020"} {
		begin := strings.ReplaceAll("-----BEGIN RSA PRIVATE KEY-----", " ", space)
		end := strings.ReplaceAll("-----END RSA PRIVATE KEY-----", " ", space)
		var block PrivateBlock
		for j, frame := range []string{"done 99% " + begin + "\n", "SyntheticBody%2B%2F%3D\n", "OtherSynthetic==\n", end + "\n"} {
			if !block.Contains(frame) {
				t.Errorf("escaped private block %d retained frame %d", i, j)
			}
		}
		prior, known := PreviousBlock(begin)
		if Text(begin) != Omitted || !known || !prior.Contains("SyntheticBody==") || block.Contains("status") {
			t.Errorf("escaped boundary mismatch in case %d", i)
		}
	}
	for i, message := range []string{
		"token%253DFAKE", "token\\u00253DFAKE", "token%5Cu003DFAKE",
		"progress=99% %xx token%25253DFAKE", "to%255Cu006ben%253AFAKE",
	} {
		if Text(message) != Omitted {
			t.Errorf("retained encoded diagnostic %d", i)
		}
	}
	for i, public := range []string{
		"token%2520updated", "tokenCount\\u00253D3", "-----BEGIN%2520PUBLIC%2520KEY-----",
		"progress=99% %xx", "phase%253Dcomplete", "token%25ZZ", "status=PASS",
	} {
		var block PrivateBlock
		if Text(public) != public || block.Contains(public) || block.Contains("status") {
			t.Errorf("suppressed ordinary encoding %d", i)
		}
	}
	var block PrivateBlock
	for i, frame := range []string{
		"-----BEGIN PRIVATE KEY-----", "SyntheticA\\nSyntheticB\\rSyntheticC",
		"SyntheticD%0ASyntheticE", "-----END PRIVATE KEY-----",
	} {
		if !block.Contains(frame) {
			t.Errorf("escaped line break interrupted frame %d", i)
		}
	}
}

func TestPrivateBlockSplitColors(t *testing.T) {
	const begin = "-----BEGIN \x1b[31mRSA\x1b[0m PRIVATE KEY-----"
	const end = "-----END \x1b[32mRSA\x1b[0m PRIVATE KEY-----"
	for _, marker := range []string{begin, end} {
		for cut := 1; cut < len(marker); cut++ {
			var block PrivateBlock
			if marker == end {
				block.Contains(begin)
			}
			block.Contains(marker[:cut])
			block.Contains(marker[cut:])
			if block.Contains("SyntheticBody==") != (marker == begin) {
				t.Errorf("unexpected color transition at cut %d, opening=%t", cut, marker == begin)
			}
		}
	}
	var block PrivateBlock
	for _, ch := range begin {
		block.Contains(string(ch))
	}
	if !block.Contains("SyntheticBody==") || !block.Contains(end) || block.Contains("status") {
		t.Error("fragmented color lost a boundary")
	}
	for _, line := range []string{"-----BEGIN \x1b[31\n", "mRSA PRIVATE KEY-----", "status"} {
		if block.Contains(line) {
			t.Error("color crossed a record separator")
		}
	}
	block.Contains("-----BEGIN \x1b[" + strings.Repeat("32;", 1<<16))
	if block.color != "\x1b[" || block.partial != "-----BEGIN " {
		t.Error("unbounded state after incomplete color")
	}
	if !block.Contains("0mRSA PRIVATE KEY-----") || !block.Contains("SyntheticA==") || !block.Contains(end) {
		t.Error("long color interrupted the block")
	}
}

func TestPrivateBlockJSONRecords(t *testing.T) {
	const begin = "-----BEGIN PRIVATE KEY-----"
	const end = "-----END PRIVATE KEY-----"
	for _, key := range []string{"message", "msg", "log", "content"} {
		wrap := func(content string) string {
			data, err := json.Marshal(map[string]any{key: content, "level": "debug", "meta": "quoted \"field\""})
			if err != nil {
				t.Fatal(err)
			}
			return string(data) + "\n"
		}
		var block PrivateBlock
		if block.Contains(wrap("SyntheticBody==")) {
			t.Error("suppressed a standalone record")
		}
		for j, line := range []string{begin, "Proc-Type: 4,ENCRYPTED", "SyntheticBody==", "SyntheticA\nSyntheticB", "[INFO] SyntheticC=", end} {
			if !block.Contains(wrap(line)) {
				t.Errorf("retained %s record %d", key, j)
			}
		}
		if _, known := PreviousBlock(wrap("SyntheticBody==")); known || block.Contains(wrap("status")) {
			t.Error("misclassified JSON body or end state")
		}
		if !block.Contains(wrap(begin+"%0A")) || !block.Contains(wrap("SyntheticA==")) || !block.Contains(wrap(end)) {
			t.Error("encoded newline in a JSON message interrupted the block")
		}
		for _, other := range []string{
			wrap("ordinary audit event"), "{\"status\":\"OK\"}\n", "{\"other\":{\"message\":\"OK\"}}\n",
			"{\"message\":false}\n", "{\"message\":\"unfinished\"\n", "{\"message\":\"OK\",\"msg\":\"OK\"}\n",
		} {
			block.Contains(wrap(begin))
			if block.Contains(other) || block.Contains(wrap("status")) {
				t.Error("unrelated JSON event extended an unterminated block")
			}
		}
	}
}

func TestPrivateBlockJSONContentFields(t *testing.T) {
	const begin = `{"@timestamp":"2026-01-01T00:00:00Z","level":"info","content":"-----BEGIN PRIVATE KEY-----"}`
	const body = `{"@timestamp":"2026-01-01T00:00:01Z","level":"info","content":"SyntheticBody=="}`
	const end = `{"@timestamp":"2026-01-01T00:00:02Z","level":"info","content":"-----END PRIVATE KEY-----"}`
	var stream PrivateBlock
	if stream.Contains(body) || !stream.Contains(begin) || !stream.Contains(body) ||
		!stream.Contains(end) || stream.Contains(body) {
		t.Fatal("incorrect block state for logx records")
	}
	if _, known := PreviousBlock(body); known {
		t.Error("body incorrectly terminated backward lookup")
	}
	for _, unrelated := range []string{
		`{"content":"ordinary audit event"}`,
		`{"content":{"message":"ok"}}`,
		`{"details":{"content":"ok"}}`,
		`{"message":"ok","content":"ok"}`,
		`{"content":"ok","msg":"ok"}`,
		`{"content":"ok","log":"ok"}`,
	} {
		stream.Contains(begin)
		if stream.Contains(unrelated) || stream.Contains(body) {
			t.Error("unrelated or ambiguous record continued a private block")
		}
	}
}

func TestPrivateBlockLogMetadata(t *testing.T) {
	// Existing message forms sometimes include non-text structured content.
	// That metadata must not suppress a valid message in the same record.
	for _, meta := range []string{`{"type":"audit"}`, `[1,2]`, `false`, `42`, `null`} {
		wrap := func(value string) string { return `{"message":"` + value + `","content":` + meta + `}` }
		var block PrivateBlock
		if !block.Contains(wrap("-----BEGIN PRIVATE KEY-----")) || !block.Contains(wrap("SyntheticBody==")) || !block.Contains(wrap("-----END PRIVATE KEY-----")) || block.Contains(wrap("status")) {
			t.Errorf("metadata interrupted existing message handling for %s", meta)
		}
	}
}

func TestCloudCredentialDiagnostics(t *testing.T) {
	for _, name := range []string{
		"AWS_SECRET_ACCESS_KEY", "secretAccessKey", "Secret-Access-Key", "secret_access_key_digest",
		"X-Amz-Signature", "x-goog-signature",
	} {
		t.Run(name, func(t *testing.T) {
			if !SensitiveField(name) || Text(name+"=SyntheticValue") != Omitted ||
				Text(`{"name":"`+name+`","value":"SyntheticValue"}`) != Omitted ||
				Text("map[Value:SyntheticValue Key:"+name+"]") != Omitted {
				t.Fatal("cloud credential retained")
			}
		})
	}
	for _, msg := range []string{
		"https://fixture.invalid/path?X-Amz-Signature=SyntheticValue",
		"https://fixture.invalid/path?mode=read&X-Goog-Signature=SyntheticValue",
		"redirect=https%3A%2F%2Ffixture.invalid%2F%3FX-Amz-Signature%3DSyntheticValue",
	} {
		if Text(msg) != Omitted {
			t.Error("signed URL retained")
		}
	}
	for _, name := range []string{
		"secretAccessKeyCount", "secretAccess", "signature", "sig", "key", "X-Amz-Algorithm",
		"X-Amz-SignatureCount", "X-Goog-SignedHeaders", "prefixX-Goog-Signature",
	} {
		if SensitiveField(name) || Text(name+"=public") != name+"=public" {
			t.Errorf("ordinary field hidden %q", name)
		}
	}
}

func TestWebhookAttributeDiagnostics(t *testing.T) {
	for _, msg := range []string{
		"map[Headers:map[X-Custom:SyntheticValue] Type:Webhook]",
		"{URL:https://fixture.invalid/SyntheticValue Provider:webhook}",
		"{Provider:webhook Status:ok URL:https://fixture.invalid/SyntheticValue}",
		"map[channel:webhook status:ok headers:map[X-Custom:SyntheticValue]]",
		"kind=webhook;status=ok;url=https://fixture.invalid/SyntheticValue",
		"headers=SyntheticValue;status=ok;provider=webhook",
		"key=secretAccessKey;status=ok;value=SyntheticValue",
		"value=SyntheticValue;type=password;status=ok",
		"kind=webhook status=ok url=https://fixture.invalid/SyntheticValue",
	} {
		if Text(msg) != Omitted {
			t.Error("webhook diagnostic retained")
		}
	}
	for _, msg := range []string{
		"type=webhookStatus;headers=public", "prototype=webhook;url=public", "kind=webhook;headersCount=1",
		"name=secretAccessKeyCount;value=2", "type=passwordless;value=public",
		"map[Type:webhookStatus Headers:public]", "map[Kind:mail URL:https://fixture.invalid/status]",
		"map[Prototype:webhook Status:ok Headers:public]", "map[Type:webhook HeadersCount:2]",
		`{"kind":"webhook status","headers":{"mode":"local"}}`,
	} {
		if Text(msg) != msg {
			t.Errorf("ordinary diagnostic hidden %q", msg)
		}
	}
}

func TestCredentialDiagnostics(t *testing.T) {
	for _, name := range []string{"passwordHash", "ACCESS_TOKEN_DIGEST", "apiKey-hash", "DbPassword_Digest", "secretHash", "passHash", "pwd_digest"} {
		t.Run(name, func(t *testing.T) {
			if !SensitiveField(name) || Text(name+"=SyntheticValue") != Omitted ||
				Text(`{"name":"`+name+`","value":"SyntheticValue"}`) != Omitted {
				t.Fatal("credential derivative was not suppressed")
			}
		})
	}
	for _, test := range []struct{ name, data string }{
		{"map", `map[type:password value:SyntheticValue]`},
		{"config-struct", `{ConfiguredSecrets:[vendorPin] Config:SyntheticValue}`},
		{"fmt-reverse", `{DefaultValue:SyntheticValue Type:Password}`},
		{"pair-map", `map[name:tokenHash values:[SyntheticValue]]`},
		{"custom", `{"configuredSecrets":["vendorPin"],"config":{"vendorPin":"SyntheticValue"}}`},
		{"string", `{"CONFIG":"{\"vendorPin\":\"SyntheticValue\"}","ConfiguredSecrets":["vendorPin"]}`},
		{"versions", `{"configured_secrets":["vendorPin"],"initialConfig":"SyntheticValue"}`},
		{"escaped", `{\"configData\":{\"pin\":\"SyntheticValue\"},\"configuredSecrets\":[\"pin\"]}`},
		{"type", `{"name":"vendorPin","type":"password","value":"SyntheticValue"}`},
		{"before", `{"DEFAULT_VALUE":"SyntheticValue","type":" Password "}`},
		{"unicode", `{"type":"pa\u0073sword","values":["SyntheticValue"]}`},
		{"quoted", `provider: {'defaultValue':'SyntheticValue','Type':'password'}`},
		{"label", `{"name":"apiKey","defaultValue":"SyntheticValue"}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			if Text(test.data) != Omitted {
				t.Fatal("credential diagnostic retained")
			}
		})
	}
	for _, text := range []string{
		`{"configuredSecrets":[],"config":{"mode":"local"}}`,
		`{"configuredSecrets":["vendorPin"],"status":"ready"}`,
		`{"configData":{"mode":"local"},"configuredSecrets":null}`,
		`{"name":"vendorPin","type":"password","label":"PIN"}`,
		`{"name":"mode","type":"text","value":"public"}`,
		`{"name":"status","value":"password updated"}`,
		"map[type:text value:password]", "{ConfiguredSecrets:[] Config:public}",
		"map[prototype:password value:hello]", "map[type:password minValue:3]",
		"compassHash=abc", "bypassHash=normal", "--- PASS: Test",
		"password_hash_count=3", "tokenHashCount: 4", "secretary=5", "hash=sample",
	} {
		if Text(text) != text {
			t.Error("ordinary metadata suppressed")
		}
	}
}

func TestFormCredentialPrivacy(t *testing.T) {
	for name, text := range map[string]string{
		"query":        "https://fixture.invalid/form?name=ApiKey&value=SyntheticValue",
		"reversed":     "value=SyntheticValue&status=ok&key=token",
		"password":     "type=password&value=SyntheticValue",
		"provider":     "kind=webhook&url=https%3A%2F%2Ffixture.invalid%2FSyntheticValue",
		"headers":      "https://fixture.invalid/?headers=SyntheticValue&channel=webhook",
		"fragment":     "/route#value=SyntheticValue&name=secret#after",
		"escaped":      "https://fixture.invalid/?name%3DApiKey%26value%3DSyntheticValue",
		"nested":       "redirect=https%3A%2F%2Ffixture.invalid%2F%3Fname%3DApiKey%26value%3DSyntheticValue",
		"bearer-form":  "reason=Bearer+SyntheticValue",
		"bearer-query": "https://fixture.invalid/?reason=bEaReR++SyntheticValue&status=ok",
		"bearer-space": "reason=Bearer%20SyntheticValue",
	} {
		t.Run(name, func(t *testing.T) {
			if got := Text(text); got != Omitted || Text(got) != Omitted {
				t.Error("sensitive form was retained")
			}
		})
	}
	for _, ordinary := range []string{
		"https://fixture.invalid/?name=token_count&value=3",
		"prototype=webhook&url=public", "type=passwordless&value=public",
		"state=done&channel=webhookStatus&headers=public",
		"kind=webhook&headersCount=1", "key=mode&value=public",
		"key=token&minValue=7", "reason=Bearer+&mode=local",
		"Bearer+count=3", "reason=NotBearer+public", "C++ test+case", "token updated",
	} {
		if Text(ordinary) != ordinary {
			t.Error("ordinary form was suppressed")
		}
	}
}
