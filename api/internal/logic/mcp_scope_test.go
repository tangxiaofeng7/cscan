package logic

import (
	"testing"

	"cscan/internal/model"
	"github.com/stretchr/testify/require"
)

func TestMCPDelegationIsExclusive(t *testing.T) {
	for _, s := range [][]string{{"*", model.MCPScope}, {model.MCPScope, "user:create"}, {"mcp:create"}, {"mcp"}} {
		_, code, _ := normalizeScopes(s)
		require.Equal(t, 400, code)
	}
	got, code, _ := normalizeScopes([]string{model.MCPScope})
	require.Zero(t, code)
	require.Equal(t, []string{model.MCPScope}, got)
}
