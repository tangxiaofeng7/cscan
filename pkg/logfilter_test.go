package pkg

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"cscan/internal/logprivacy"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
	"github.com/zeromicro/go-zero/core/stores/redis"
)

const privateFixture = "private-fixture-91"

func logRecords(t *testing.T, buf *bytes.Buffer, count int) []map[string]any {
	t.Helper()
	require.NotContains(t, buf.String(), privateFixture)
	lines := bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n"))
	require.Len(t, lines, count)
	records := make([]map[string]any, count)
	for i, line := range lines {
		require.NoError(t, json.Unmarshal(line, &records[i]))
	}
	return records
}

func TestFilteredLogWriterLevels(t *testing.T) {
	var out bytes.Buffer
	w := NewFilteredLogWriter(logx.NewWriter(&out), []string{"/poll"})
	msg := "Authorization: Bearer " + privateFixture
	w.Alert(msg)
	w.Debug(msg)
	w.Error(msg)
	w.Info(msg)
	w.Severe(msg)
	w.Slow(msg)
	w.Stack(msg)
	w.Stat(msg)
	levels := []string{"alert", "debug", "error", "info", "fatal", "slow", "error", "stat"}
	for i, entry := range logRecords(t, &out, len(levels)) {
		require.Equal(t, levels[i], entry["level"])
		require.Equal(t, logprivacy.Omitted, entry["content"])
	}
	out.Reset()
	const poll = "GET /poll"
	w.Info(poll)
	w.Stat(poll + "?token=" + privateFixture)
	w.Error(poll)
	w.Slow(poll)
	w.Info(map[string]string{"path": "/poll"})
	w.Stat("requests completed")
	records := logRecords(t, &out, 4)
	require.Equal(t, "error", records[0]["level"])
	require.Equal(t, poll, records[0]["content"])
	require.Equal(t, "slow", records[1]["level"])
	require.Equal(t, map[string]any{"path": "/poll"}, records[2]["content"])
	require.Equal(t, "requests completed", records[3]["content"])
	require.NoError(t, w.Close())
}

func TestFilteredLogWriterPlatformKeys(t *testing.T) {
	var out bytes.Buffer
	w := NewFilteredLogWriter(logx.NewWriter(&out), nil)
	w.Info(map[string]string{
		"CSCAN_AI_CONFIG_KEY": privateFixture,
		"CSCAN_PROXY_KEY":     privateFixture,
		"details":             "cscan_pat_" + privateFixture + strings.Repeat("a", 43-len(privateFixture)),
		"prefix":              "cscan_pat_XY",
	})
	require.Equal(t, map[string]any{
		"CSCAN_AI_CONFIG_KEY": logprivacy.Omitted,
		"CSCAN_PROXY_KEY":     logprivacy.Omitted,
		"details":             logprivacy.Omitted,
		"prefix":              "cscan_pat_XY",
	}, logRecords(t, &out, 1)[0]["content"])
}

type fixtureLogError struct{ Detail string }

func (fixtureLogError) Error() string { panic("error details must never be formatted") }

type fixtureLogJSON struct{ Detail string }

func (fixtureLogJSON) MarshalJSON() ([]byte, error) { panic("custom serialization must not run") }

type fixtureLogString string

func (fixtureLogString) String() string { panic("custom formatting must not run") }

func TestFilteredLogWriterStructuredFields(t *testing.T) {
	var out bytes.Buffer
	w := NewFilteredLogWriter(logx.NewWriter(&out), nil)
	headers := map[string][]string{"Authorization": {privateFixture}, "mode": {"local"}}
	data := struct {
		Action      string `json:"action"`
		Password    string `json:"alias"`
		Access      string `json:"accessToken,omitempty"`
		Internal    string `json:"-"`
		unexported  string
		Headers     map[string][]string
		Diagnostics []any
	}{
		Action: "profile.updated", Password: privateFixture, Access: privateFixture,
		Internal: privateFixture, unexported: privateFixture, Headers: headers,
		Diagnostics: []any{fixtureLogError{privateFixture}, "mongodb://" + privateFixture, logx.Field("Cookie", privateFixture)},
	}
	fields := []logx.LogField{
		logx.Field("trace", "trace-17"), logx.Field("actor", 23), logx.Field("success", true),
		logx.Field("duration", 5*time.Millisecond), logx.Field("details", &data),
		logx.Field("X-Worker-Key", []string{privateFixture}), logx.Field("password="+privateFixture, privateFixture),
		logx.Field("failure", fixtureLogError{privateFixture}),
	}
	for _, write := range []func(any, ...logx.LogField){w.Debug, w.Error, w.Info, w.Slow, w.Stat} {
		write("account activity", fields...)
	}
	for _, entry := range logRecords(t, &out, 5) {
		require.Equal(t, "account activity", entry["content"])
		require.Equal(t, "trace-17", entry["trace"])
		require.Equal(t, 23.0, entry["actor"])
		require.Equal(t, true, entry["success"])
		require.Equal(t, "5ms", entry["duration"])
		require.Equal(t, logprivacy.Omitted, entry["X-Worker-Key"])
		require.Equal(t, "pkg.fixtureLogError", entry["failure"])
		require.Equal(t, map[string]any{
			"action": "profile.updated", "alias": logprivacy.Omitted, "accessToken": logprivacy.Omitted,
			"Headers":     map[string]any{"Authorization": logprivacy.Omitted, "mode": []any{"local"}},
			"Diagnostics": []any{"pkg.fixtureLogError", logprivacy.Omitted, map[string]any{"Cookie": logprivacy.Omitted}},
		}, entry["details"])
	}
	require.Same(t, &data, fields[4].Value)
	require.Equal(t, []string{privateFixture}, fields[5].Value)
	require.Equal(t, "password="+privateFixture, fields[6].Key)
	require.Equal(t, privateFixture, headers["Authorization"][0])
	require.Equal(t, privateFixture, data.Access)
}

func TestFilteredLogWriterOpaqueAndCyclicValues(t *testing.T) {
	var out bytes.Buffer
	w := NewFilteredLogWriter(logx.NewWriter(&out), nil)
	w.Error(fixtureLogError{privateFixture})
	type node struct {
		ID   int
		Next *node
	}
	item := &node{ID: 7}
	item.Next = item
	repeated := map[string]string{"name": "retained"}
	loop := make([]any, 1)
	loop[0] = loop
	payload := map[string]any{"item": item, "list": loop, "repeat": []any{repeated, repeated}, "none": nil}
	payload["self"] = payload
	w.Info(payload)
	w.Debug([]any{
		[]byte(privateFixture), []rune(privateFixture), fixtureLogJSON{privateFixture}, fixtureLogString(privateFixture),
		map[int]string{1: privateFixture}, math.NaN(), make([]int, 1024),
	})
	records := logRecords(t, &out, 3)
	require.Equal(t, "pkg.fixtureLogError", records[0]["content"])
	require.Equal(t, map[string]any{
		"item": map[string]any{"ID": 7.0, "Next": logprivacy.Omitted},
		"list": []any{logprivacy.Omitted}, "none": nil, "self": logprivacy.Omitted,
		"repeat": []any{map[string]any{"name": "retained"}, map[string]any{"name": "retained"}},
	}, records[1]["content"])
	values := records[2]["content"].([]any)
	require.Len(t, values, 7)
	for _, v := range values {
		require.Equal(t, logprivacy.Omitted, v)
	}
}

func TestFilteredLogWriterAttributePairs(t *testing.T) {
	var out bytes.Buffer
	w := NewFilteredLogWriter(logx.NewWriter(&out), nil)
	type attribute struct{ Key, Value string }
	type credentials struct {
		Internal string `bson:"client_secret,omitempty"`
		Service  string
	}
	w.Info([]any{
		attribute{"DB_PASSWORD", privateFixture},
		attribute{"operation", "account.edit"},
		map[string]any{"name": "api_key", "values": []string{privateFixture}},
		credentials{privateFixture, "example"},
	})
	require.Equal(t, []any{
		map[string]any{"Key": "DB_PASSWORD", "Value": logprivacy.Omitted},
		map[string]any{"Key": "operation", "Value": "account.edit"},
		map[string]any{"name": "api_key", "values": logprivacy.Omitted},
		map[string]any{"Internal": logprivacy.Omitted, "Service": "example"},
	}, logRecords(t, &out, 1)[0]["content"])
}

func TestFilteredLogWriterMixedAttributesAndWebhook(t *testing.T) {
	var out bytes.Buffer
	w := NewFilteredLogWriter(logx.NewWriter(&out), nil)
	type attribute struct {
		Label string   `json:"nAmE"`
		Data  []string `json:"VaLuEs"`
	}
	headers := map[string]string{"X-Custom": privateFixture}
	w.Info([]any{
		attribute{"Authorization", []string{privateFixture}},
		map[string]any{"kEy": "DB_PASSWORD", "VaLue": privateFixture},
		map[string]any{"TYPE": "WebHook", "Url": privateFixture, "Headers": headers, "status": "ok"},
		map[string]any{"bodyTemplate": privateFixture, "url": privateFixture, "headers": headers},
		map[string]any{"webhookUrl": privateFixture, "headers": headers},
		map[string]any{"url": "https://hooks.slack.com/services/" + privateFixture, "headers": headers},
		map[string]any{"name": "webhook", "url": privateFixture, "headers": headers},
	})
	w.Info("settings", logx.Field("VALUE", privateFixture), logx.Field("kEy", "clientSecret"))
	w.Info("notify", logx.Field("headers", headers), logx.Field("webhookUrl", privateFixture))
	w.Info("audit", logx.Field("headers", map[string]string{
		"mode": "local", "key": "column", "url": "https://example.invalid",
	}), logx.Field("url", "https://example.invalid/status"))
	records := logRecords(t, &out, 4)
	require.Equal(t, []any{
		map[string]any{"nAmE": "Authorization", "VaLuEs": logprivacy.Omitted},
		map[string]any{"kEy": "DB_PASSWORD", "VaLue": logprivacy.Omitted},
		map[string]any{"TYPE": "WebHook", "Url": logprivacy.Omitted, "Headers": logprivacy.Omitted, "status": "ok"},
		map[string]any{"bodyTemplate": logprivacy.Omitted, "url": logprivacy.Omitted, "headers": logprivacy.Omitted},
		map[string]any{"webhookUrl": logprivacy.Omitted, "headers": logprivacy.Omitted},
		map[string]any{"url": logprivacy.Omitted, "headers": logprivacy.Omitted},
		map[string]any{"name": "webhook", "url": logprivacy.Omitted, "headers": logprivacy.Omitted},
	}, records[0]["content"])
	require.Equal(t, logprivacy.Omitted, records[1]["VALUE"])
	require.Equal(t, logprivacy.Omitted, records[2]["headers"])
	require.Equal(t, map[string]any{"mode": "local", "key": "column", "url": "https://example.invalid"}, records[3]["headers"])
	require.Equal(t, "https://example.invalid/status", records[3]["url"])
	require.Equal(t, privateFixture, headers["X-Custom"])
}

func TestFilteredLogWriterWebhookWhitespace(t *testing.T) {
	var out bytes.Buffer
	w := NewFilteredLogWriter(logx.NewWriter(&out), nil)
	w.Info("request", logx.Field(" headers ", privateFixture), logx.Field(" URL ", privateFixture),
		logx.Field(" Provider ", " Webhook "), logx.Field("status", "ok"))
	w.Info(map[string]string{" headers ": privateFixture, " url ": privateFixture, " kind ": "webhook"})
	entries := logRecords(t, &out, 2)
	require.Equal(t, "ok", entries[0]["status"])
	require.Equal(t, logprivacy.Omitted, entries[0][" headers "])
	require.Equal(t, logprivacy.Omitted, entries[0][" URL "])
	content := entries[1]["content"].(map[string]any)
	require.Equal(t, logprivacy.Omitted, content[" headers "])
	require.Equal(t, logprivacy.Omitted, content[" url "])
}

func TestFilteredLogWriterCloudCredentials(t *testing.T) {
	var out bytes.Buffer
	w := NewFilteredLogWriter(logx.NewWriter(&out), nil)
	w.Info("settings", logx.Field("AWS_SECRET_ACCESS_KEY", privateFixture), logx.Field("secretAccessKeyCount", 3))
	w.Info(map[string]string{"name": "secretAccessKey", "value": privateFixture})
	w.Info("request", logx.Field("headers", map[string]string{"X-Custom": privateFixture}),
		logx.Field("url", "https://fixture.invalid/path?X-Amz-Signature="+privateFixture))
	w.Info("map[Headers:map[X-Custom:" + privateFixture + "] Type:Webhook]")
	w.Info("audit", logx.Field("signature", "public"), logx.Field("X-Goog-Signature", privateFixture))
	entries := logRecords(t, &out, 5)
	require.Equal(t, logprivacy.Omitted, entries[0]["AWS_SECRET_ACCESS_KEY"])
	require.Equal(t, 3.0, entries[0]["secretAccessKeyCount"])
	require.Equal(t, map[string]any{"name": "secretAccessKey", "value": logprivacy.Omitted}, entries[1]["content"])
	require.Equal(t, logprivacy.Omitted, entries[2]["headers"])
	require.Equal(t, logprivacy.Omitted, entries[2]["url"])
	require.Equal(t, logprivacy.Omitted, entries[3]["content"])
	require.Equal(t, "public", entries[4]["signature"])
	require.Equal(t, logprivacy.Omitted, entries[4]["X-Goog-Signature"])
}

func TestFilteredLogWriterServiceCredentials(t *testing.T) {
	var out bytes.Buffer
	w := NewFilteredLogWriter(logx.NewWriter(&out), nil)
	// Exercise the application's actual Redis configuration type without a connection.
	var cfg redis.RedisConf
	cfg.Host, cfg.Pass = "local", privateFixture
	w.Error("settings", logx.Field("redis", cfg), logx.Field("workerKey", privateFixture))
	w.Info([]any{
		map[string]string{"name": "Pass", "value": privateFixture},
		map[string]string{"pwd": privateFixture, "bypass": "false"},
	})
	entries := logRecords(t, &out, 2)
	data := entries[0]["redis"].(map[string]any)
	require.Equal(t, "local", data["Host"])
	require.Equal(t, logprivacy.Omitted, data["Pass"])
	require.Equal(t, logprivacy.Omitted, entries[0]["workerKey"])
	require.Equal(t, []any{
		map[string]any{"name": "Pass", "value": logprivacy.Omitted},
		map[string]any{"pwd": logprivacy.Omitted, "bypass": "false"},
	}, entries[1]["content"])
	require.Equal(t, privateFixture, cfg.Pass)
}

func TestFilteredLogWriterConsecutiveRecords(t *testing.T) {
	const header = "-----BEGIN PRIVATE KEY-----"
	const body = "SyntheticLogxBlockOnly99=="
	const footer = "-----END PRIVATE KEY-----"
	for _, level := range []string{"alert", "debug", "error", "info", "severe", "slow", "stack", "stat"} {
		t.Run(level, func(t *testing.T) {
			var out bytes.Buffer
			w := NewFilteredLogWriter(logx.NewWriter(&out), nil)
			emit := map[string]func(any){
				"alert": w.Alert, "debug": func(v any) { w.Debug(v) },
				"error": func(v any) { w.Error(v) }, "info": func(v any) { w.Info(v) },
				"severe": w.Severe, "slow": func(v any) { w.Slow(v) },
				"stack": w.Stack, "stat": func(v any) { w.Stat(v) },
			}[level]
			emit(header)
			emit(body)
			emit(footer)
			emit("audit retained")
			rows := logRecords(t, &out, 4)
			for _, row := range rows[:3] {
				require.Equal(t, logprivacy.Omitted, row["content"])
			}
			require.Equal(t, "audit retained", rows[3]["content"])
		})
	}

	t.Run("independent streams", func(t *testing.T) {
		var out, other bytes.Buffer
		w := NewFilteredLogWriter(logx.NewWriter(&out), []string{"/poll"})
		w.Info(header)
		w.Debug("ready")
		NewFilteredLogWriter(logx.NewWriter(&other), nil).Info("ready")
		w.Info("GET /poll")
		w.Info(body)
		w.Info("audit retained")
		w.Info("ready")
		rows := logRecords(t, &out, 5)
		require.Equal(t, "ready", logRecords(t, &other, 1)[0]["content"])
		require.Equal(t, "ready", rows[1]["content"])
		require.Equal(t, logprivacy.Omitted, rows[2]["content"])
		require.Equal(t, "audit retained", rows[3]["content"])
		require.Equal(t, "ready", rows[4]["content"])
	})
}

func TestFilteredLogWriterRecordBoundaries(t *testing.T) {
	type entry string
	var out bytes.Buffer
	w := NewFilteredLogWriter(logx.NewWriter(&out), nil)
	w.Info("-----BEGIN PRI")
	w.Info("VATE KEY-----")
	w.Info("ready")
	w.Info(entry("-----BEGIN PRIVATE KEY-----"))
	w.Info(entry("SyntheticMarker=="))
	w.Info(entry("-----END PRIVATE KEY-----"))
	w.Info("done")
	rows := logRecords(t, &out, 7)
	require.Equal(t, "ready", rows[2]["content"])
	require.Equal(t, logprivacy.Omitted, rows[4]["content"])
	require.Equal(t, "done", rows[6]["content"])
}

func TestFilteredLogWriterConcurrentRecords(t *testing.T) {
	w := NewFilteredLogWriter(logx.NewWriter(io.Discard), nil)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 10 {
				w.Info("-----BEGIN PRIVATE KEY-----")
				w.Info("SyntheticBlock==")
				w.Debug("ordinary event")
				w.Info("-----END PRIVATE KEY-----")
			}
		})
	}
	wg.Wait()
	require.NoError(t, w.Close())
}

func TestFilteredLogWriterDeclaredCredentials(t *testing.T) {
	t.Run("structured", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewFilteredLogWriter(logx.NewWriter(&buf), nil)
		w.Info(map[string]any{
			"provider": "mock", "configuredSecrets": []string{"vendorPin"},
			"config": map[string]string{"vendorPin": privateFixture},
			"child":  map[string]any{"config": "public"},
		})
		w.Error(struct {
			Config            string
			ConfiguredSecrets []string
			Status            string
		}{privateFixture, []string{"vendorPin"}, "ready"})
		result := logRecords(t, &buf, 2)
		require.Equal(t, "mock", result[0]["content"].(map[string]any)["provider"])
		require.Equal(t, logprivacy.Omitted, result[0]["content"].(map[string]any)["config"])
		require.Equal(t, map[string]any{"config": "public"}, result[0]["content"].(map[string]any)["child"])
		require.Equal(t, "ready", result[1]["content"].(map[string]any)["Status"])
	})
	t.Run("fields", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewFilteredLogWriter(logx.NewWriter(&buf), nil)
		w.Info("saved", logx.Field("configData", privateFixture), logx.Field("CONFIGURED_SECRETS", []any{"vendorPin"}), logx.Field("phase", "test"))
		w.Debug("description", logx.Field("defaultValue", privateFixture), logx.Field("type", " Password "))
		result := logRecords(t, &buf, 2)
		require.Equal(t, logprivacy.Omitted, result[0]["configData"])
		require.Equal(t, "test", result[0]["phase"])
		require.Equal(t, logprivacy.Omitted, result[1]["defaultValue"])
	})
	t.Run("descriptor", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewFilteredLogWriter(logx.NewWriter(&buf), nil)
		w.Info([]any{
			map[string]any{"type": "password", "value": privateFixture, "name": "vendorPin"},
			map[string]any{"type": "text", "value": "public"},
			map[string]any{"type": "password", "values": []string{privateFixture}},
		})
		fields := logRecords(t, &buf, 1)[0]["content"].([]any)
		require.Equal(t, "public", fields[1].(map[string]any)["value"])
		require.Equal(t, logprivacy.Omitted, fields[0].(map[string]any)["value"])
	})
	t.Run("derived", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewFilteredLogWriter(logx.NewWriter(&buf), nil)
		w.Info(map[string]any{"passwordHash": privateFixture, "token_digest": privateFixture, "tokenHashCount": 2})
		content := logRecords(t, &buf, 1)[0]["content"].(map[string]any)
		require.Equal(t, float64(2), content["tokenHashCount"])
	})
	t.Run("empty", func(t *testing.T) {
		var buf bytes.Buffer
		w := NewFilteredLogWriter(logx.NewWriter(&buf), nil)
		w.Info("audit", logx.Field("config", "public"), logx.Field("configuredSecrets", []string{}))
		w.Info(map[string]any{"config": "public", "configuredSecrets": nil})
		result := logRecords(t, &buf, 2)
		require.Equal(t, "public", result[0]["config"])
		require.Equal(t, "public", result[1]["content"].(map[string]any)["config"])
	})
}

func TestFilteredLogWriterFormValues(t *testing.T) {
	var out bytes.Buffer
	w := NewFilteredLogWriter(logx.NewWriter(&out), nil)
	w.Info("https://fixture.invalid/?name=ApiKey&value=" + privateFixture)
	w.Error("completed", logx.Field("details", "headers="+privateFixture+"&channel=webhook"))
	w.Debug(map[string]string{"note": "reason=Bearer+" + privateFixture, "phase": "ok"})
	const ordinary = "type=passwordless&value=public"
	w.Info(ordinary)
	if bytes.Contains(out.Bytes(), []byte(privateFixture)) {
		t.Fatal("writer retained a synthetic value")
	}
	entries := logRecords(t, &out, 4)
	require.Equal(t, logprivacy.Omitted, entries[0]["content"])
	require.Equal(t, logprivacy.Omitted, entries[1]["details"])
	require.Equal(t, map[string]any{"note": logprivacy.Omitted, "phase": "ok"}, entries[2]["content"])
	require.Equal(t, ordinary, entries[3]["content"])
}
