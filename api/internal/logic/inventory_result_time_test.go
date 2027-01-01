package logic

import (
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
)

func TestInventoryResultTimestamp(t *testing.T) {
	at := time.Date(2026, 12, 27, 0, 1, 2, 0, time.FixedZone("Shanghai", 8*3600))
	require.Empty(t, inventoryResultTime(time.Time{}))
	require.Equal(t, "2026-12-26T16:01:02Z", inventoryResultTime(at))
	row := DirectoryItem(&model.DirScanResult{CreateTime: at.UTC(), UpdateTime: at, ScanTime: at})
	require.Equal(t, "2026-12-26T16:01:02Z", row.CreateTime)
	require.Equal(t, row.CreateTime, row.UpdateTime)
	require.Equal(t, row.CreateTime, row.ScanTime)
}
