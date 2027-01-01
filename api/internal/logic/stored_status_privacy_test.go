package logic

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStoredStatusNamePrivacy(t *testing.T) {
	db, s := workerStatusFixture(t)
	for key, name := range map[string]string{
		"record-a":    "east-01",
		"record-b":    "token=private-name",
		"record-c":    "private-control\r\nnode",
		"record-d":    "  ",
		"record-e":    "",
		"load":        "private-load",
		"install_key": "private-install",
	} {
		body, err := json.Marshal(WorkerStatus{WorkerName: name})
		require.NoError(t, err)
		require.NoError(t, db.Set("cscan:worker:"+key, string(body)))
	}
	resp, err := NewWorkerListLogic(t.Context(), s).StoredWorkerList()
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	require.Len(t, resp.List, 1)
	require.Equal(t, "east-01", resp.List[0].Name)
	body, err := json.Marshal(resp)
	require.NoError(t, err)
	require.NotContains(t, string(body), "private-")
}

func TestStoredStatusFieldPrivacy(t *testing.T) {
	db, s := workerStatusFixture(t)
	const stamp = "2020-01-02 03:04:05"
	for key, status := range map[string]WorkerStatus{
		"record-a": {
			WorkerName: "east-01", IP: "192.0.2.10", UpdateTime: stamp,
			Tools: map[string]bool{"alpha": true, "beta": false},
		},
		"record-b": {
			WorkerName: "east-02", IP: "token=private-ip", UpdateTime: "private-time\nline",
			Tools: map[string]bool{"alpha": true, "token=private-tool": false, "private-key\tline": true},
		},
		"record-c": {
			WorkerName: "east-03", IP: "192.0.2.11\rprivate-line", UpdateTime: "token=private-stamp",
		},
	} {
		body, err := json.Marshal(status)
		require.NoError(t, err)
		require.NoError(t, db.Set("cscan:worker:"+key, string(body)))
	}
	resp, err := NewWorkerListLogic(t.Context(), s).StoredWorkerList()
	require.NoError(t, err)
	require.Zero(t, resp.Code)
	require.Len(t, resp.List, 3)
	first, second, third := resp.List[0], resp.List[1], resp.List[2]
	require.Equal(t, "east-01", first.Name)
	require.Equal(t, "192.0.2.10", first.IP)
	require.Equal(t, stamp, first.UpdateTime)
	require.Equal(t, map[string]bool{"alpha": true, "beta": false}, first.Tools)
	require.Equal(t, "east-02", second.Name)
	require.Equal(t, map[string]bool{"alpha": true}, second.Tools)
	require.Equal(t, "east-03", third.Name)
	require.Empty(t, second.IP)
	require.Empty(t, second.UpdateTime)
	require.Empty(t, third.IP)
	require.Empty(t, third.UpdateTime)
	body, err := json.Marshal(resp)
	require.NoError(t, err)
	require.NotContains(t, string(body), "private-")
}
