package geolocation

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestInitFailureIsReportedToEveryCaller(t *testing.T) {
	dir := t.TempDir()
	manager := &ProviderManager{}
	for range 2 {
		err := manager.InitWithConfig(Config{Enabled: true, DataDir: dir})
		require.ErrorIs(t, err, ErrDatabaseNotFound)
		require.False(t, manager.IsEnabled())
	}
}

func TestClosedProviderIsUnavailable(t *testing.T) {
	provider := &Ip2RegionProvider{}
	manager := &ProviderManager{provider: provider}
	for range 2 {
		require.NoError(t, manager.Close())
		require.False(t, manager.IsEnabled())
		require.Nil(t, manager.GetProvider())
		_, err := provider.Search("127.0.0.1")
		require.ErrorIs(t, err, ErrServiceNotInitialized)
	}
}
