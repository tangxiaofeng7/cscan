package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestManagementConfigPrivacy(t *testing.T) {
	for _, raw := range []string{
		`{}`, `{"note":"ordinary","value":9007199254740993}`,
		`{"customHeaders":[{"key":"Accept","value":"text/plain"}],"other":{"name":"timezone","value":"UTC"}}`,
		`{"nested":[{"name":"password"},{"value":"ordinary"}],"configuredSecrets":[],"config":{"visible":true}}`,
	} {
		require.False(t, RestrictedConfig(raw))
	}
	for _, raw := range []string{
		"", "null", "[]", `{} {}`, `{"n":1,"N":2}`, `{"x":{"note":"[redacted]"}}`, `{"note":" **** "}`,
		`{"nested":{"\u0074oken":"synthetic"}}`, `{"note":"Authorization: Bearer fixture"}`,
		`{"fields":[{"value":"fixture","name":"password"}]}`, `{"name":"apiKey","defaultValue":"fixture"}`,
		`{"type":"PASSWORD","values":["fixture"]}`, `{"initialConfig":{"display":"fixture"},"configuredSecrets":["x"]}`,
		`{"url":"https://user:fixture@example.invalid/"}`, `{"note":"token%3Dfixture"}`,
	} {
		require.True(t, RestrictedConfig(raw))
	}
}
