package common

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateScanPorts(t *testing.T) {
	config := func(ports interface{}) map[string]interface{} {
		return map[string]interface{}{"portscan": map[string]interface{}{"ports": ports}}
	}
	for _, valid := range []map[string]interface{}{nil, {}, {"portscan": nil}, config(nil), config("top1000"), config("1-65535")} {
		require.NoError(t, ValidateScanPorts(valid))
	}
	require.ErrorContains(t, ValidateScanPorts(config("1-6553565535")), "6553565535")
}
