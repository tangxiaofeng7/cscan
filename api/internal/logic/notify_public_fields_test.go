package logic

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNotifyPublicFieldPrivacy(t *testing.T) {
	for _, tc := range []struct{ name, field string }{
		{"server", `"server":"apiKey=fixture"`},
		{"server URL", `"serverUrl":"https://example.invalid/cscan_pat_fixture"`},
		{"username", `"username":"Bearer fixture"`},
		{"from", `"fromAddress":"cscan_mcp_fixture@example.invalid"`},
		{"subject", `"subject":"通知 token%3Dfixture"`},
		{"channel", `"channel":"#team\u0000fixture"`},
		{"chat", `"chatId":"[redacted]"`},
		{"parse mode", `"parseMode":"****"`},
		{"method", `"method":"POST\r\nfixture"`},
		{"port", `"port":"secret=fixture"`},
		{"priority", `"priority":"\u007ffixture"`},
		{"recipients", `"toAddresses":"ops@example.invalid\r\nBearer fixture"`},
		{"recipient array", `"toAddresses":["ops@example.invalid","password=fixture"]`},
		{"recipient control", `"toAddresses":["ops@example.invalid","team\nfixture"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"password":"stored-secret","useTLS":true,` + tc.field + `}`
			public, configured := notifyConfigView(raw)
			require.JSONEq(t, `{"useTLS":true}`, public)
			require.Equal(t, []string{"password"}, configured)
			result, err := mergeNotifyConfig("", raw, nil)
			require.ErrorIs(t, err, invalidNotifyConfig)
			require.Empty(t, result)
		})
	}

	t.Run("ordinary fields and multiline recipients", func(t *testing.T) {
		const raw = `{"subject":"任务完成通知","server":"smtp.example.invalid","serverUrl":"https://example.invalid/app","port":"465","priority":5,"username":"ops@example.invalid","toAddresses":"ops@example.invalid, a@example.invalid\r\nb@example.invalid","channel":"#general","chatId":"-17","parseMode":"MarkdownV2","method":"POST","skipVerify":false}`
		public, configured := notifyConfigView(raw)
		require.JSONEq(t, raw, public)
		require.Empty(t, configured)
		saved, err := mergeNotifyConfig("", raw, nil)
		require.NoError(t, err)
		require.Contains(t, saved, `"toAddresses":["ops@example.invalid","a@example.invalid","b@example.invalid"]`)
		public, _ = notifyConfigView(saved)
		require.JSONEq(t, saved, public)
	})

	t.Run("repair with stored secret", func(t *testing.T) {
		const previous = `{"password":"Bearer fixture","subject":"apiKey=fixture"}`
		saved, err := mergeNotifyConfig(previous, `{"subject":"更新通知","password":""}`, nil)
		require.NoError(t, err)
		require.JSONEq(t, `{"password":"Bearer fixture","subject":"更新通知"}`, saved)
		public, configured := notifyConfigView(saved)
		require.JSONEq(t, `{"subject":"更新通知"}`, public)
		require.Equal(t, []string{"password"}, configured)
	})
}
