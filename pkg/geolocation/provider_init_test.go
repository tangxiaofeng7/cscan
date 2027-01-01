package geolocation

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/lionsoul2014/ip2region/binding/golang/xdb"
	"github.com/stretchr/testify/require"
)

func TestLocalDataInitErrors(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		dir := t.TempDir()
		if corrupt {
			require.NoError(t, os.WriteFile(filepath.Join(dir, IPv4FileName), []byte("truncated"), 0600))
		}
		m := new(ProviderManager)
		cfg := Config{Enabled: true, DataDir: dir}
		err := m.InitWithConfig(cfg)
		require.Error(t, err)
		if corrupt {
			require.ErrorIs(t, err, ErrDatabaseInvalid)
		} else {
			require.ErrorIs(t, err, ErrDatabaseNotFound)
		}
		require.ErrorIs(t, m.InitWithConfig(cfg), err)
		require.False(t, m.IsEnabled())
	}
	disabled := new(ProviderManager)
	require.NoError(t, disabled.InitWithConfig(Config{Enabled: false, DataDir: t.TempDir()}))
	require.False(t, disabled.IsEnabled())
}

// A single synthetic segment with no real address or location data. Only
// opening, closing and rejecting damaged files are in scope here.
func localDataFixture(version *xdb.Version) []byte {
	const offset = xdb.HeaderInfoLength + xdb.VectorIndexRows*xdb.VectorIndexCols*xdb.VectorIndexSize
	data := make([]byte, offset+version.SegmentIndexSize)
	binary.LittleEndian.PutUint16(data, xdb.Structure30)
	binary.LittleEndian.PutUint16(data[2:], uint16(xdb.VectorIndexPolicy))
	binary.LittleEndian.PutUint32(data[8:], offset)
	binary.LittleEndian.PutUint32(data[12:], offset)
	binary.LittleEndian.PutUint16(data[16:], uint16(version.Id))
	binary.LittleEndian.PutUint16(data[18:], 4)
	binary.LittleEndian.PutUint32(data[xdb.HeaderInfoLength:], offset)
	binary.LittleEndian.PutUint32(data[xdb.HeaderInfoLength+4:], offset)
	return data
}

func TestLocalDataPair(t *testing.T) {
	for _, name := range []string{
		"valid", "legacy-v4", "missing-second", "short-second", "wrong-family",
		"no-segment", "bad-start", "bad-end", "misaligned", "unknown-version",
	} {
		t.Run(name, func(t *testing.T) {
			cfg := Config{Enabled: true, DataDir: t.TempDir()}
			first, second := GetDataFilePath(cfg.DataDir)
			v4, v6 := localDataFixture(xdb.IPv4), localDataFixture(xdb.IPv6)
			want := ErrDatabaseInvalid
			switch name {
			case "valid":
				want = nil
			case "legacy-v4":
				want = nil
				binary.LittleEndian.PutUint16(v4, xdb.Structure20)
				clear(v4[16:20])
			case "missing-second":
				want = ErrDatabaseNotFound
			case "short-second":
				v6 = v6[:100]
			case "wrong-family":
				v6 = v4
			case "no-segment":
				v4 = v4[:len(v4)-xdb.IPv4.SegmentIndexSize]
			case "bad-start":
				binary.LittleEndian.PutUint32(v6[8:], 0)
			case "bad-end":
				binary.LittleEndian.PutUint32(v4[12:], ^uint32(0))
			case "misaligned":
				binary.LittleEndian.PutUint32(v6[12:], binary.LittleEndian.Uint32(v6[8:])+1)
				v6 = append(v6, 0)
			case "unknown-version":
				binary.LittleEndian.PutUint16(v4, 0)
			}
			require.NoError(t, os.WriteFile(first, v4, 0600))
			if name != "missing-second" {
				require.NoError(t, os.WriteFile(second, v6, 0600))
			}
			var manager ProviderManager
			t.Cleanup(func() { require.NoError(t, manager.Close()) })
			var group sync.WaitGroup
			results := make([]error, 8)
			for i := range results {
				group.Go(func() { results[i] = manager.InitWithConfig(cfg) })
			}
			group.Wait()
			for _, err := range results {
				require.ErrorIs(t, err, want)
			}
			require.Equal(t, want == nil, manager.IsEnabled())
			require.NoError(t, manager.Close())
			require.False(t, manager.IsEnabled())
			// On Windows this also detects open handles left by the loader.
			require.NoError(t, os.Rename(first, first+".closed"))
			if name != "missing-second" {
				require.NoError(t, os.Rename(second, second+".closed"))
			}
		})
	}
}
