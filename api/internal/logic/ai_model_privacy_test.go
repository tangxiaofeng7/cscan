package logic

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAIModelListPrivacy(t *testing.T) {
	c := AIClient{protocol: "openai", apiKey: "synthetic-private"}
	reply := c.configResponse([]byte(`{"data":[{"id":"model-b"},{"id":"model-a"},{"id":"model-b"},
		{"id":"model\nprivate"},{"id":"token=private"},{"id":"[redacted]"},{"id":"invalid|value"},
		{"id":"synthetic%2Dprivate"},{"id":"<private>"},{"id":"apiKey%3Dprivate"}]}`), true)
	require.Zero(t, reply.Code)
	require.Equal(t, []string{"model-a", "model-b"}, reply.Models)
	for _, raw := range []string{
		`{"data":[{"id":"model-a"}],"data":[{"id":"model-b"}]}`,
		`{"data":[{"id":"model-a","ID":"model-b"}]}`,
		`{"error":"private","Error":null,"data":[{"id":"model-a"}]}`,
	} {
		rejected := c.configResponse([]byte(raw), true)
		require.Equal(t, 502, rejected.Code)
		require.Equal(t, "INVALID_RESPONSE", rejected.Reason)
		require.Empty(t, rejected.Models)
		require.NotContains(t, rejected.Msg, "private")
	}
}
