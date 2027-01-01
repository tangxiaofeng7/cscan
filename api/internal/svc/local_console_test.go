//go:build localconsole

package svc

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestConsoleArchiveShutdown(t *testing.T) {
	s := &ServiceContext{LogCollector: LocalLogDirectory()}
	require.NotPanics(t, s.LogCollector.Stop)
	require.NotPanics(t, s.Close)
	require.NotPanics(t, s.Close)
}
