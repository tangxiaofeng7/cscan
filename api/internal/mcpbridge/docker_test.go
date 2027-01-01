package mcpbridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	apiBase  = "http://cscan-api:8888"
	cscan    = apiBase + "/api/v1"
	artex    = "http://artex:8787/api"
	endpoint = apiBase + "/api/mcp"
)

type object = map[string]any
type lab struct {
	*testing.T
	client   http.Client
	jwt, art string
}

func (l *lab) request(url, token string, body any, want int) []byte {
	l.Helper()
	method := "GET"
	if body != nil {
		method = "POST"
	}
	buf, err := json.Marshal(body)
	require.NoError(l, err)
	req, err := http.NewRequest(method, url, bytes.NewReader(buf))
	require.NoError(l, err)
	if body == nil {
		req.Body = nil
		req.ContentLength = 0
	}
	req.Header.Set("Content-Type", "application/json")
	if url == endpoint {
		req.Header.Set("X-API-Key", token)
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("MCP-Protocol-Version", "2025-06-18")
	} else if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := l.client.Do(req)
	require.NoError(l, err, url)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(l, err)
	require.Equal(l, want, resp.StatusCode, url)
	return data
}

func decode[T any](t *testing.T, raw []byte) T {
	t.Helper()
	var out T
	require.NoError(t, json.Unmarshal(raw, &out))
	return out
}
func (l *lab) api(path string, body object) object {
	l.Helper()
	v := decode[object](l.T, l.request(cscan+path, l.jwt, body, 200))
	require.EqualValues(l, 0, v["code"], "%s %v", path, v["msg"])
	return v
}
func (l *lab) artJSON(url string, body any) object {
	l.Helper()
	return decode[object](l.T, l.request(url, l.art, body, 200))
}
func (l *lab) wait(url string) {
	l.Helper()
	require.Eventually(l, func() bool {
		r, err := l.client.Get(url)
		if err != nil {
			return false
		}
		r.Body.Close()
		return r.StatusCode == 200
	}, 60*time.Second, 500*time.Millisecond, url)
}

// TestDockerARTEX uses a separate container on the internal bridge.
// The public UI proxy denies MCP, so check the API's own authentication here.
func TestDockerARTEX(t *testing.T) {
	if os.Getenv("CSCAN_DOCKER_LAB") != "1" {
		if os.Getenv("CSCAN_TEST_MCP_FIXTURE") == "1" {
			runFixtureLab(t)
			return
		}
		t.Skip("run docker/mcp/verify.ps1")
	}
	require.True(t, localInventoryTransport(), "expected an internal network without external routes")
	seen := make(map[string]string)
	for _, name := range []string{"cscan-api", "artex", "mongodb", "redis", "postgres"} {
		addrs, err := net.DefaultResolver.LookupNetIP(t.Context(), "ip4", name)
		require.NoError(t, err)
		require.Len(t, addrs, 1)
		ip := addrs[0]
		require.False(t, ip.IsLoopback() || ip.IsUnspecified())
		require.NotContains(t, seen, ip.String())
		seen[ip.String()] = name
	}
	t.Log("Docker DNS resolved five independent backend addresses")
	l := lab{T: t, client: http.Client{Timeout: 15 * time.Second}}
	l.wait(cscan + "/health")
	l.wait(artex + "/auth/status")
	password := os.Getenv("LAB_PASSWORD")
	require.NotEmpty(t, password)
	login := object{"username": "mcpadmin", "password": password}
	l.api("/register", login)
	l.jwt = l.api("/login", login)["token"].(string)
	l.art = l.artJSON(artex+"/auth/init", object{"password": password})["token"].(string)
	t.Log("cscan register/login and ARTEX first-use initialization passed")

	ctx := t.Context()
	conn, err := mongo.Connect(ctx, options.Client().ApplyURI("mongodb://mongodb:27017"))
	require.NoError(t, err)
	defer conn.Disconnect(context.Background())
	db := conn.Database("cscan_mcp_lab")
	for _, name := range []string{"organization", "asset", "maintask"} {
		n, err := db.Collection(name).CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.Zero(t, n, name)
	}
	require.Empty(t, decode[[]object](t, l.request(artex+"/companies", l.art, nil, 200)))
	require.Empty(t, l.api("/organization/list", object{})["list"])
	l.request(endpoint, "", object{}, 401)
	regular := l.api("/user/token/create", object{"name": "scope check", "scopes": []string{"*"}, "expiresAt": time.Now().Add(time.Hour).Unix()})
	l.request(endpoint, regular["token"].(string), object{}, 401)
	l.api("/user/token/setStatus", object{"id": regular["id"], "status": "disable"})
	for _, invalid := range []object{
		{"scopes": []string{model.MCPScope}},
		{"scopes": []string{model.MCPScope, "*"}},
	} {
		invalid["name"] = "invalid"
		invalid["expiresAt"] = 0
		require.EqualValues(t, 400, decode[object](t, l.request(cscan+"/user/token/create", l.jwt, invalid, 200))["code"])
	}
	t.Log("verified empty organizations, tasks, assets and companies; no seeded inventory. Anonymous and general keys rejected.")
}
