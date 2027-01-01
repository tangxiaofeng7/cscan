package worker

import (
	"context"
	"testing"
	"time"

	"cscan/internal/scanner"

	"github.com/stretchr/testify/require"
)

func TestQueuedAssetsIgnoreLaterChanges(t *testing.T) {
	saved := make(chan []*scanner.Asset, 1)
	w := newTestWorker(1)
	w.asyncWriter = NewAsyncResultWriter(AsyncWriterConfig{FlushInterval: 10 * time.Millisecond}, AsyncWriteCallbacks{
		SaveAssets: func(_ context.Context, _, _ string, assets []*scanner.Asset) error {
			saved <- assets
			return nil
		},
	})
	asset := &scanner.Asset{Host: "192.0.2.1", Port: 80, Service: "http", App: make([]string, 1, 4)}
	asset.App[0] = "nginx"
	require.NoError(t, w.saveAssetResultWithFallback(context.Background(), "task", "", []*scanner.Asset{asset}))

	// 下一阶段在入库前继续修改同一对象。
	asset.Service, asset.App[0] = "changed", "changed"
	w.asyncWriter.Start()
	defer w.asyncWriter.Stop()

	got := (<-saved)[0]
	require.Equal(t, "http", got.Service)
	require.Equal(t, []string{"nginx"}, got.App)
}
