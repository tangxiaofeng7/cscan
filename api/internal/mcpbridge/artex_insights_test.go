package mcpbridge

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// The optional executable is built from docker/mcp/testdata/artex-client.go in
// ARTEX's Go module. No changes to the receiver or external credentials are needed.
func TestMCPInsightsARTEXCoreToolTLS(t *testing.T) {
	executable := os.Getenv("CSCAN_TEST_ARTEX_ADAPTER")
	if executable == "" {
		t.Skip("requires a local ARTEX acceptance client")
	}
	require.True(t, filepath.IsAbs(executable))
	t.Run("Expanded", func(t *testing.T) { verifyARTEXTools(t, executable, false) })
	t.Run("JobsOnly", func(t *testing.T) { verifyARTEXTools(t, executable, true) })
}

func verifyARTEXTools(t *testing.T, executable string, jobsOnly bool) {
	f := newInsightFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()

	queries := f.queries(t)
	personal := model.MCPPersonalTools()
	args := map[string]bson.M{}
	var tools []string
	for _, tool := range model.MCPTools() {
		if jobsOnly && !slices.Contains(personal, tool) {
			continue
		}
		if q, ok := queries[tool]; ok {
			tools = append(tools, tool)
			args[tool] = q.input
		}
	}
	if jobsOnly {
		require.Len(t, tools, 5)
		require.ElementsMatch(t, personal, tools)
	} else {
		require.Len(t, tools, 47)
		require.Subset(t, tools, personal)
	}
	_, err := f.db.Collection("user_tokens").UpdateOne(ctx, bson.M{"user_id": f.owner}, bson.M{
		"$set": bson.M{"mcp_grant.tools": tools, "mcp_grant.platform": !jobsOnly},
	})
	require.NoError(t, err)
	endpointHandler, stopMCP := f.service.endpoint()
	t.Cleanup(stopMCP)
	server := httptest.NewTLSServer(endpointHandler)
	defer server.Close()

	cmd := exec.CommandContext(ctx, executable)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	require.NoError(t, err)
	out, err := cmd.StdoutPipe()
	require.NoError(t, err)
	require.NoError(t, cmd.Start())
	defer func() {
		_ = in.Close()
		if cmd.ProcessState == nil {
			cancel()
			_ = cmd.Wait()
		}
	}()
	writer := json.NewEncoder(in)
	reader := json.NewDecoder(out)
	require.NoError(t, writer.Encode(bson.M{
		"URL": server.URL + "/api/mcp", "Key": f.key, "Root": server.Certificate().Raw, "Calls": args,
		"Denied": bson.M{"projectId": f.org.Hex(), "taskId": f.otherTask.Hex()},
	}))
	for range tools {
		var response struct {
			Name string
			Data map[string]any
		}
		require.NoError(t, reader.Decode(&response))
		name, result := response.Name, response.Data
		require.Contains(t, args, name)
		delete(args, name)
		encoded, err := json.Marshal(result)
		require.NoError(t, err)
		for _, marker := range []string{privateSample, f.other.Hex(), f.foreignAsset.Hex(), f.foreignReport.Hex(), "192.0.2.1"} {
			require.NotContains(t, string(encoded), marker, name)
		}
		switch name {
		case "list_surface_services", "list_surface_vulnerabilities":
			require.Contains(t, string(encoded), "a.example.org", name)
		case "list_surface_js", "list_surface_sensitive_info":
			rows := result["list"].([]any)
			require.Len(t, rows, 1)
			require.Equal(t, []any{surfaceSample}, rows[0].(map[string]any)["extractedResults"], name)
		default:
			require.NotContains(t, string(encoded), "a.example.org")
			require.NotContains(t, string(encoded), surfaceSample)
		}
		if model.HasPlatformSummary([]string{name}) {
			require.Equal(t, "platform", result["scope"])
			result = result["data"].(map[string]any)
		} else if model.IsPersonalTool(name) {
			require.Equal(t, "owner", result["scope"])
			require.Len(t, result, 2)
			result = result["data"].(map[string]any)
			if _, complete := queries[name].expected["code"]; complete {
				require.Len(t, result, len(queries[name].expected), name)
			}
			t.Logf("ARTEX %s status=%v", name, result["status"])
		}
		for key, expected := range queries[name].expected {
			require.EqualValues(t, expected, result[key], "%s %s", name, key)
		}
	}
	require.Empty(t, args)
	audits := f.db.Collection("mcp_audit")
	for _, name := range tools {
		filter := bson.M{"action": name, "outcome": "success", "actor_id": f.owner.Hex()}
		n, err := audits.CountDocuments(ctx, filter)
		require.NoError(t, err)
		require.EqualValues(t, 1, n, name)
	}
	for _, name := range personal {
		n, err := audits.CountDocuments(ctx, bson.M{"action": name, "outcome": "denied", "actor_id": f.owner.Hex()})
		require.NoError(t, err)
		require.EqualValues(t, 1, n, name)
	}
	if !jobsOnly {
		n, err := audits.CountDocuments(ctx, bson.M{"action": "get_task_progress", "outcome": "denied"})
		require.NoError(t, err)
		require.EqualValues(t, 1, n)
		t.Log("ARTEX foreign task denied")
	}
	t.Logf("ARTEX CoreTool verified TLS, %d exact descriptors and audited calls, 5 personal tools denied an unowned or malformed probe", len(tools))
	_, err = f.db.Collection("user_tokens").UpdateOne(ctx, bson.M{"user_id": f.owner}, bson.M{
		"$set": bson.M{"status": model.StatusDisable},
	})
	require.NoError(t, err)
	require.NoError(t, writer.Encode("disabled"))
	var done string
	require.NoError(t, reader.Decode(&done))
	require.Equal(t, "revoked", done)
	require.NoError(t, cmd.Wait())
	n, err := audits.CountDocuments(ctx, bson.M{"action": "auth", "outcome": "denied"})
	require.NoError(t, err)
	require.GreaterOrEqual(t, n, int64(len(tools)+1))
	t.Logf("All %d cached calls and a fresh discovery failed after disable", len(tools))
}
