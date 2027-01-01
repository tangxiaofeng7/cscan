package logic

import (
	"bytes"
	"encoding/json"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestProxyMaskedFieldIntegrity(t *testing.T) {
	const marker = "fixture-privileged"
	node := model.ProxyNode{
		ID: "0123456789abcdef01234567", Protocol: "http", Host: "record.invalid", Port: 8080,
		Name: "token=" + marker, Username: "password=" + marker, Remark: "Bearer " + marker,
	}
	before := model.ProxyConfig{Nodes: []model.ProxyNode{node}}
	snapshot := proxySnapshot(before)
	view := snapshot.Nodes[0].ProxyNode
	require.Equal(t, node, before.Nodes[0])
	for _, item := range []any{snapshot, proxyChanges(model.ProxyConfig{}, before), proxyChanges(before, model.ProxyConfig{})} {
		data, err := json.Marshal(item)
		require.NoError(t, err)
		require.False(t, bytes.Contains(data, []byte(marker)))
	}
	kept := view
	require.True(t, restoreProxyFields(&kept, node))
	require.True(t, kept.Name == node.Name && kept.Username == node.Username && kept.Remark == node.Remark)
	submitted := node
	require.False(t, restoreProxyFields(&submitted, model.ProxyNode{}))
	other := view
	other.ID = "0123456789abcdef01234568"
	require.False(t, restoreProxyFields(&other, node))
	other = view
	other.Host = "another.invalid"
	require.False(t, restoreProxyFields(&other, node))
	other = view
	other.Name = "Public"
	require.False(t, restoreProxyFields(&view, other))
	require.Empty(t, (ProxyActor{Name: node.Name}).clean().Name)
}

func TestProxyHistoryTypedFields(t *testing.T) {
	const marker = "fixture-privileged"
	fields := map[string][]any{
		"nodes": {bson.A{"Office"}, []any{"token=" + marker}}, "phases": {[]string{}, []string{"ordinary"}},
		"username": {nil, bson.M{"raw": marker}}, "enabled": {false, marker},
		"port": {int32(80), int64(443)}, "host": {marker}, "note": {nil, nil},
		"remark": {nil, []any{marker}}, "password": {nil, marker},
	}
	changes := []model.ProxyChange{{Name: "password=" + marker, Target: "node:" + marker, Action: marker, Fields: fields}}
	redactProxyChanges(changes)
	data, err := json.Marshal(changes)
	require.NoError(t, err)
	require.False(t, bytes.Contains(data, []byte(marker)))
	require.Len(t, fields, 4)
	require.Equal(t, []string{"Office"}, fields["nodes"][0])
	require.Equal(t, []any{nil, "set"}, fields["password"])
	require.Equal(t, []any{int32(80), int64(443)}, fields["port"])
	require.Equal(t, []any{[]string{}, []string{"ordinary"}}, fields["phases"])
}

func TestStoredProxyDiagnostics(t *testing.T) {
	row := model.ProxyCheckRecord{
		Error: "国内：代理拒绝转发；海外：探测目标不可达", Domestic: model.ProxyCheckLink{Error: "代理拒绝转发"},
		Overseas: model.ProxyCheckLink{Error: "探测目标不可达"}, NodeName: "Office",
	}
	original := row
	RedactProxyCheck(&row)
	require.Equal(t, original, row)
	row.Error += " raw diagnostic"
	row.Domestic.ExitIP = "fe80::1%private"
	row.Domestic.Region = "private"
	row.Overseas.Error = ""
	RedactProxyCheck(&row)
	require.Equal(t, "代理检测失败", row.Error)
	require.Empty(t, row.Domestic.ExitIP)
	require.Empty(t, row.Domestic.Region)
	require.NotEmpty(t, row.Overseas.Error)
}
