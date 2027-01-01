package mcpbridge

import (
	"crypto/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The host can't test Linux network isolation itself. Run the same test binary's
// Linux build inside the original lab, replacing only the external application.
// No workers, published ports, registry pulls or pre-existing databases.
func runFixtureLab(t *testing.T) {
	root, err := filepath.Abs("../../..")
	require.NoError(t, err)
	stage := t.TempDir()
	project := "cscan-fixture-" + strings.ToLower(rand.Text())
	image := project + ":lab"
	t.Setenv("GOOS", "linux")
	t.Setenv("GOARCH", "amd64")
	t.Setenv("CGO_ENABLED", "0")
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "-mod=readonly")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("COMPOSE_DISABLE_ENV_FILE", "1")
	t.Setenv("COMPOSE_PROFILES", "")
	t.Setenv("LAB_PG", rand.Text())
	t.Setenv("LAB_JWT", rand.Text()+rand.Text())
	t.Setenv("LAB_WORKER", rand.Text()+rand.Text())
	t.Setenv("LAB_PASSWORD", "Q1c"+rand.Text())

	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		text := string(out)
		for _, key := range []string{"LAB_PG", "LAB_JWT", "LAB_WORKER", "LAB_PASSWORD"} {
			text = strings.ReplaceAll(text, os.Getenv(key), "[redacted]")
		}
		require.NoError(t, err, "%s %s\n%s", name, args[0], text)
		return text
	}
	endpoint := os.Getenv("DOCKER_HOST")
	if endpoint == "" || os.Getenv("DOCKER_CONTEXT") != "" {
		endpoint = strings.TrimSpace(run("docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}"))
	}
	require.True(t, strings.HasPrefix(endpoint, "npipe://") || strings.HasPrefix(endpoint, "unix://"), "local Docker required")
	run("docker", "image", "inspect", "--format", "{{.Id}}", "mongo:6", "redis:7-alpine", "postgres:16-alpine")
	run("go", "build", "-o", filepath.Join(stage, "cscan-api"), "./api")
	run("go", "build", "-o", filepath.Join(stage, "artex-fixture"), "./tools/artexfixture")
	run("go", "test", "-c", "-o", filepath.Join(stage, "mcp.test"), "./api/internal/mcpbridge")
	config, err := os.ReadFile(filepath.Join(root, "docker/cscan-api.yaml"))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(stage, "cscan.yaml"), config, 0600))
	run("docker", "build", "--network=none", "--pull=false", "-t", image, "-f", "docker/mcp/fixture.Dockerfile", stage)
	defer run("docker", "image", "rm", image)

	compose := func(args ...string) string {
		t.Helper()
		base := []string{"compose", "-p", project, "-f", "docker/mcp/compose.yaml", "-f", "docker/mcp/fixture.yaml"}
		return run("docker", append(base, args...)...)
	}
	defer compose("down", "--volumes", "--timeout", "3")
	compose("up", "--pull", "never", "--no-build", "--wait", "--wait-timeout", "90",
		"mongodb", "postgres", "redis", "artex", "cscan-api")
	bridge := run("docker", "network", "inspect", "--format", "{{.Internal}} {{len .Containers}}", project+"_backend")
	require.Equal(t, "true 5", strings.TrimSpace(bridge))
	result := compose("run", "--rm", "--no-deps", "--pull", "never", "-T", "checks")
	t.Logf("isolated ARTEX fixture, original Go checks\n%s", result)
	require.NotContains(t, result, "--- SKIP:")
	for _, name := range []string{"TestInventoryTransportRoutes", "TestDockerARTEX"} {
		require.Contains(t, result, "--- PASS: "+name+" ")
	}
}
