package logic

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/internal/notification"
	"cscan/pkg/notify"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Loopback only. Discard authentication, never relay mail.
func acceptFixtureMail(conn net.Conn, received chan<- []string, messages chan<- string) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	client := textproto.NewConn(conn)
	if client.PrintfLine("220 localhost") != nil {
		return
	}
	var envelope []string
	for {
		line, err := client.ReadLine()
		if err != nil {
			return
		}
		response := "250 ok"
		switch {
		case strings.HasPrefix(line, "EHLO "):
			response = "250-localhost\r\n250 AUTH PLAIN"
		case strings.HasPrefix(line, "AUTH "):
			response = "235 ok"
		case strings.HasPrefix(line, "MAIL FROM:"):
		case strings.HasPrefix(line, "RCPT TO:"):
			envelope = append(envelope, strings.TrimPrefix(line, "RCPT TO:"))
		case line == "DATA":
			if client.PrintfLine("354 ready") != nil {
				return
			}
			body, err := client.ReadDotBytes()
			if err != nil {
				return
			}
			if received != nil {
				received <- envelope
			}
			if messages != nil {
				messages <- string(body)
			}
			_ = client.PrintfLine("250 queued")
			return
		default:
			return
		}
		if client.PrintfLine("%s", response) != nil {
			return
		}
	}
}

func TestNotifyOutcomeMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	sink, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { sink.Close() })
	messages := make(chan string, 8)
	go func() {
		for {
			conn, err := sink.Accept()
			if err != nil {
				return
			}
			acceptFixtureMail(conn, nil, messages)
		}
	}()
	cfg, err := json.Marshal(notify.SMTPConfig{Server: "127.0.0.1", Port: sink.Addr().(*net.TCPAddr).Port,
		Username: "fixture", FromAddress: "from@example.invalid", ToAddresses: []string{"local@example.invalid"}})
	require.NoError(t, err)
	_, err = db.Collection("notify_config").InsertOne(ctx, model.NotifyConfig{
		Provider: "smtp", Status: "enable", Config: string(cfg), MessageTemplate: "{{statusEmoji}} 扫描任务完成\n\n任务名称: {{taskName}}",
	})
	require.NoError(t, err)
	rdb := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { rdb.Close() })
	service := notification.NewService(db, rdb)
	for _, tc := range []struct{ status, warning, title, reason string }{
		{"SUCCESS", "", "扫描任务完成", ""},
		{"PARTIAL", "parse_error", "扫描任务部分完成", "结果解析失败"},
		{"FAILURE", "tool_unavailable", "扫描任务失败", "工具不可用"},
		{"FAILURE", "phase_lease_conflict", "扫描任务失败", "阶段回执租约冲突"},
		{"PARTIAL", "provider_error", "扫描任务部分完成", "第三方服务报错"},
		{"PARTIAL", "private-text", "扫描任务部分完成", "检查范围不完整"},
		{"SUCCESS", "timeout", "扫描任务部分完成", "超时"},
		{"SUCCESS", "legacy", "扫描任务部分完成", "超时"},
	} {
		t.Run(tc.status+"_"+tc.warning, func(t *testing.T) {
			id := primitive.NewObjectID()
			summary := &model.TaskScanSummary{Outcome: tc.status, Complete: tc.status == "SUCCESS"}
			if tc.warning == "legacy" {
				summary.Phases = map[string]model.TaskPhaseSummary{"phase": {Status: model.TaskPhaseComplete, Coverage: model.TaskPhaseCoverage{TimedOut: 1}}}
			} else if tc.warning != "" {
				summary.WarningCodes = []string{tc.warning}
			}
			_, err := db.Collection("maintask").InsertOne(ctx, model.MainTask{Id: id, TaskId: id.Hex(), Name: id.Hex(), Status: tc.status, ScanSummary: summary})
			require.NoError(t, err)
			require.NoError(t, service.NotifyTaskCompleted(ctx, id.Hex(), tc.status))
			select {
			case msg := <-messages:
				require.Contains(t, msg, id.Hex())
				require.NotContains(t, msg, "private-text")
				require.Contains(t, msg, "Subject: "+tc.title)
				require.Contains(t, msg, tc.reason)
				if tc.reason != "" {
					require.NotContains(t, msg, "扫描任务完成")
					require.NotContains(t, msg, "✅")
				}
			case <-time.After(4 * time.Second):
				t.Fatal("no local mail received")
			}
		})
	}
}

func TestNotifyDeliveryMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	store := model.NewNotifyConfigModel(db)
	s := &svc.ServiceContext{NotifyConfigModel: store}
	encode := func(t *testing.T, value any) string {
		t.Helper()
		data, err := json.Marshal(value)
		require.NoError(t, err)
		return string(data)
	}
	t.Run("malformed headers", func(t *testing.T) {
		for _, header := range []any{"[", "null", `{"X-Test":null}`, `{"X-Test":1}`, `{"Bad Key":"v"}`,
			map[string]any{"X-Test": "line\nbreak"}, map[string]any{"X-Test": false}} {
			res, err := NewNotifyConfigSaveLogic(ctx, s).NotifyConfigSave(&types.NotifyConfigSaveReq{
				Provider: "webhook", Status: "disable", Config: encode(t, map[string]any{"headers": header}),
			})
			require.NoError(t, err)
			require.Equal(t, 400, res.Code)
		}
	})
	for _, provider := range []string{"smtp", "webhook"} {
		t.Run(provider, func(t *testing.T) {
			// Use a fresh namespace even if a malformed save regresses.
			ctx, db := disposableReportDatabase(t)
			store := model.NewNotifyConfigStore(db, "fixture-notice-store")
			s := &svc.ServiceContext{NotifyConfigModel: store, MongoDB: db}
			received := make(chan []string, 5)
			var config string
			var expected []string
			if provider == "smtp" {
				sink, err := net.Listen("tcp4", "127.0.0.1:0")
				require.NoError(t, err)
				t.Cleanup(func() { sink.Close() })
				go func() {
					for {
						conn, err := sink.Accept()
						if err != nil {
							return
						}
						acceptFixtureMail(conn, received, nil)
					}
				}()
				config = encode(t, map[string]any{
					"server": "127.0.0.1", "port": sink.Addr().(*net.TCPAddr).Port,
					"username": "fixture", "password": "private-synthetic", "fromAddress": "from@example.invalid",
					"toAddresses": " first@example.invalid \r\n  \n second@example.invalid ",
				})
				expected = []string{"<first@example.invalid>", "<second@example.invalid>"}
			} else {
				sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					received <- r.Header.Values("X-Test")
					w.WriteHeader(http.StatusNoContent)
				}))
				t.Cleanup(sink.Close)
				config = encode(t, map[string]any{"url": sink.URL, "headers": `{"X-Test":"fixture"}`})
				expected = []string{"fixture"}
			}
			save, err := NewNotifyConfigSaveLogic(ctx, s).NotifyConfigSave(&types.NotifyConfigSaveReq{
				Name: "local", Provider: provider, Config: config, Status: "enable",
			})
			require.NoError(t, err)
			require.Zero(t, save.Code)
			row, err := store.FindByProvider(ctx, provider)
			require.NoError(t, err)
			require.NotNil(t, row)
			test, err := NewNotifyConfigTestLogic(ctx, s).NotifyConfigTest(&types.NotifyConfigTestReq{
				Id: row.Id.Hex(), Provider: provider, Revision: row.EditRevision(), Config: "{}",
			})
			require.NoError(t, err)
			require.Zero(t, test.Code)
			check := func() {
				t.Helper()
				require.Len(t, received, 1)
				require.Equal(t, expected, <-received)
			}
			check()
			// Both the current stored representation and legacy text must load without rewriting the database.
			for _, raw := range []string{row.Config, config} {
				service := notify.NewNotifyService()
				require.NoError(t, service.LoadConfigsFromDB([]notify.ConfigItem{{Provider: provider, Config: raw, Status: "enable"}}))
				require.NoError(t, service.SendTaskNotification(ctx, &notify.NotifyResult{TaskName: "fixture", Status: "SUCCESS"}))
				check()
			}
		})
	}
}
