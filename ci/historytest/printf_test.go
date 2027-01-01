//go:build regressionhistory

package historytest

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Preserve the format literal (or its absence) and argument count. Give
// go vet only a synthetic call with inert arguments, never archived code,
// imports or compiler directives. This checks arity, not argument types.
func formatFixture(t *testing.T, source []byte, method string) []byte {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "history.go", source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var selected []string
	for node := range ast.Preorder(file) {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) == 0 || call.Ellipsis.IsValid() {
			continue
		}
		fn, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || fn.Sel.Name != method || !isIdent(fn.X, "fmt") {
			continue
		}
		format := "message"
		if literal, ok := call.Args[0].(*ast.BasicLit); ok && literal.Kind == token.STRING {
			s, err := strconv.Unquote(literal.Value)
			if err != nil {
				t.Fatal(err)
			}
			format = strconv.Quote(s)
		}
		switch method {
		case "Errorf":
			last, ok := call.Args[len(call.Args)-1].(*ast.SelectorExpr)
			if !ok || !isIdent(last.X, "response") || last.Sel.Name != "Message" {
				continue
			}
		case "Sprintf":
			if !strings.HasPrefix(format, `"jsfinder_list:`) {
				continue
			}
		}
		selected = append(selected, format+strings.Repeat(", arg", len(call.Args)-1))
	}
	if len(selected) != 1 {
		t.Fatalf("expected one historical fmt.%s call, got %d", method, len(selected))
	}
	return []byte("package fixture\nimport \"fmt\"\nfunc check(message string, arg any) { _ = fmt." +
		method + "(" + selected[0] + ") }\n")
}

func isIdent(expr ast.Expr, name string) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == name
}

func TestHistoricalPrintf(t *testing.T) {
	for _, tc := range []struct{ id, path, method, want string }{
		{"0e439e8", "scheduler/chunk_manager.go", "Errorf", "non-constant format string in call to fmt.Errorf"},
		{"1618cd3", "api/internal/logic/jsfinderlogic.go", "Sprintf", "fmt.Sprintf format %v reads arg #10"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			before, after := sourcePair(t, tc.id, tc.path)
			path := filepath.Join(t.TempDir(), "fixture.go")
			for i, src := range [][]byte{before, after} {
				if err := os.WriteFile(path, formatFixture(t, src, tc.method), 0600); err != nil {
					t.Fatal(err)
				}
				result, err := exec.Command("go", "vet", "-printf", path).CombinedOutput()
				if i == 0 {
					if err == nil || !bytes.Contains(result, []byte(tc.want)) {
						t.Errorf("parent must fail go vet with %q: %v %s", tc.want, err, result)
					}
				} else if err != nil {
					t.Errorf("repair failed go vet: %v %s", err, result)
				}
			}
		})
	}
}
