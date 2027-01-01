package logic

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAIProbeResponseContract(t *testing.T) {
	client := aiConfigHTTPClient("example.invalid")
	require.Positive(t, client.Timeout)
	require.LessOrEqual(t, client.Timeout, 30*time.Second)
	for _, protocol := range []string{"openai", "anthropic"} {
		t.Run(protocol, func(t *testing.T) {
			c := AIClient{protocol: protocol}
			for _, reply := range []string{
				`{"choices":[{"message":{"content":" "}}],"content":[{"text":" "}]} `,
				`{"choices":[{}],"content":[{}]}`,
				`{"error":{"message":"private"},"choices":[{"message":{"content":"ok"}}],"content":[{"text":"ok"}]}`,
			} {
				result := c.configResponse([]byte(reply), false)
				require.Equal(t, "INVALID_RESPONSE", result.Reason)
				require.NotContains(t, result.Msg, "private")
			}
			valid := `{"choices":[{"message":{"content":"ok"}}],"content":[{"type":"text","text":"ok"}]}`
			require.Zero(t, c.configResponse([]byte(valid), false).Code)
		})
	}
}
