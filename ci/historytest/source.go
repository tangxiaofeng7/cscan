//go:build regressionhistory

// Package historytest reads original Go files as data. Only current checks
// run in CI. Archived code is never checked out, compiled or executed.
package historytest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

func git(args ...string) ([]byte, error) {
	repo := os.Getenv("CSCAN_HISTORY_REPO")
	if repo == "" {
		repo = "../.."
	}
	return exec.Command("git", append([]string{"-C", repo}, args...)...).Output()
}

var auditedCommits = sync.OnceValues(func() ([]string, error) {
	data, err := git("rev-list", "f50ecad6de0ec9eeac03006be3e912976147a35c")
	return strings.Fields(string(data)), err
})

func auditedRevision(t *testing.T, commit string) string {
	t.Helper()
	commits, err := auditedCommits()
	if err != nil {
		t.Fatalf("read audited history (full Git history required): %v", err)
	}
	var sha string
	for _, candidate := range commits {
		if strings.HasPrefix(candidate, commit) {
			if sha != "" {
				t.Fatalf("ambiguous historical revision %s", commit)
			}
			sha = candidate
		}
	}
	if sha == "" {
		t.Fatalf("missing historical revision %s", commit)
	}
	return sha
}

func sourcePair(t *testing.T, commit, path string) (before, after []byte) {
	t.Helper()
	sha := auditedRevision(t, commit)
	read := func(rev string) []byte {
		object := rev + ":" + path
		data, err := git("cat-file", "blob", object)
		if err != nil {
			t.Fatalf("read %s: %v (full Git history required)", object, err)
		}
		return data
	}
	return read(sha + "^"), read(sha)
}

// Check requires an actual finding in the parent and a clean repair. A
// missing object, parse error or unrelated diagnostic is not a finding.
func Check(t *testing.T, commit, path string, violates func(*ast.File) bool) {
	t.Helper()
	CheckCounts(t, commit, path, [2]int{1, 0}, func(file *ast.File) int {
		if violates(file) {
			return 1
		}
		return 0
	})
}

// CheckCounts also represents partial repairs that needed a later follow-up.
func CheckCounts(t *testing.T, commit, path string, want [2]int, findings func(*ast.File) int) {
	t.Helper()
	before, after := sourcePair(t, commit, path)
	for i, data := range [][]byte{before, after} {
		file, err := parser.ParseFile(token.NewFileSet(), path, data, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		if got := findings(file); got != want[i] {
			t.Errorf("%s (repaired=%t): got %d findings, want %d", path, i == 1, got, want[i])
		}
	}
}
