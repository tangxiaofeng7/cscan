//go:build regressionhistory

package historytest

import (
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"testing"
)

// Resolve only reviewed dependencies from today's module. In particular,
// old import paths, build directives and go.mod files cannot select a
// dependency or execute an archived tool. The source itself stays in memory.
func currentImports(t *testing.T, files *token.FileSet) types.Importer {
	t.Helper()
	out, err := exec.Command("go", "list", "-export", "-f", "{{.ImportPath}}\t{{.Export}}",
		"fmt", "slices", "strings", "context", "time", "github.com/zeromicro/go-zero/core/logx",
		"go.mongodb.org/mongo-driver/bson", "go.mongodb.org/mongo-driver/mongo",
		"go.mongodb.org/mongo-driver/mongo/options").Output()
	if err != nil {
		t.Fatalf("load current type information: %v", err)
	}
	exports := map[string]string{}
	for line := range strings.Lines(string(out)) {
		name, path, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || path == "" {
			t.Fatalf("no type information for %q", name)
		}
		exports[name] = path
	}
	return importer.ForCompiler(files, "gc", func(path string) (io.ReadCloser, error) {
		if file := exports[path]; file != "" {
			return os.Open(file)
		}
		return nil, fmt.Errorf("outside historical comparison")
	})
}

func TestHistoricalTypes(t *testing.T) {
	files := token.NewFileSet()
	imports := currentImports(t, files)
	for _, tc := range []struct {
		id, path, diagnostic string
	}{
		{"4d08fcb", "scheduler/config.go", `"slices" imported and not used`},
		{"1b7b962", "model/indexes.go", "mixture of field:value and value elements in struct literal"},
		{"2a1d664", "api/internal/logic/poclogic.go", "undefined: logx.Warnf"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			before, after := sourcePair(t, tc.id, tc.path)
			for i, source := range [][]byte{before, after} {
				file, err := parser.ParseFile(files, tc.path, source, parser.SkipObjectResolution)
				if err != nil {
					t.Fatal(err)
				}
				// A single file can refer to declarations in other files.
				// Count only the specific diagnostic being tested.
				found := false
				config := types.Config{Importer: imports, Error: func(err error) {
					if err.(types.Error).Msg == tc.diagnostic {
						found = true
					}
				}}
				_, _ = config.Check(file.Name.Name, files, []*ast.File{file}, nil)
				if found != (i == 0) {
					t.Errorf("fixed=%t: unexpected match=%t for %q", i == 1, found, tc.diagnostic)
				}
			}
		})
	}
}

// Check declarations and callers across files in the same revision. Use
// Git only to narrow the input. A comment or string is never a declaration.
func symbols(t *testing.T, rev, dir, caller, receiver, symbol string) (declared, used bool) {
	t.Helper()
	paths, err := git("grep", "-lzF", "-e", symbol, rev, "--", dir+"/*.go", caller)
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 {
			return false, false
		}
		t.Fatal(err)
	}
	for _, obj := range strings.Split(strings.TrimSuffix(string(paths), "\x00"), "\x00") {
		_, file, ok := strings.Cut(obj, ":")
		if !ok {
			t.Fatal("expected a historical object path")
		}
		if file != caller && (path.Dir(file) != dir || strings.HasSuffix(file, "_test.go")) {
			continue
		}
		data, err := git("cat-file", "blob", obj)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, data, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for node := range ast.Preorder(f) {
			switch n := node.(type) {
			case *ast.FuncDecl:
				if file != caller && n.Recv == nil && n.Name.Name == symbol {
					declared = true
				}
			case *ast.CallExpr:
				if file != caller {
					continue
				}
				if receiver == "" && isIdent(n.Fun, symbol) {
					used = true
				} else if sel, ok := n.Fun.(*ast.SelectorExpr); ok && isIdent(sel.X, receiver) && sel.Sel.Name == symbol {
					used = true
				}
			}
		}
	}
	return declared, used
}

func TestHistoricalDeclarations(t *testing.T) {
	t.Run("931f48c", func(t *testing.T) {
		sha := auditedRevision(t, "931f48c")
		for i, ref := range []string{sha + "^", sha} {
			declared, used := symbols(t, ref, "api/internal/handler/asset", "api/internal/handler/routes.go", "asset", "PortListHandler")
			if !used || declared != (i == 1) {
				t.Fatalf("handler reference=%t declaration=%t for %s", used, declared, ref)
			}
		}
	})
	t.Run("b02f18b", func(t *testing.T) {
		// This change removed a package and its tests together. A stale
		// test would refer to the deleted symbol. Neither complete tree
		// demonstrates a broken build, so this is only a consistency check.
		sha := auditedRevision(t, "b02f18b")
		for i, ref := range []string{sha + "^", sha} {
			declared, used := symbols(t, ref, "api/internal/swagger", "api/internal/swagger/reflector_test.go", "", "NewReflector")
			if declared != (i == 0) || used != declared {
				t.Fatalf("test reference=%t declaration=%t for %s", used, declared, ref)
			}
		}
	})
}
