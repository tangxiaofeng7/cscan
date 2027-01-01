package notify

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Current webhook payloads contain only scalar values, so a delivery test
// cannot force Marshal to fail. Keep the error visible when new fields arrive.
func TestNotificationJSONErrorsNotDiscarded(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	if err != nil || len(paths) == 0 {
		t.Fatalf("cannot find package source: %v", err)
	}
	files := token.NewFileSet()
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range file.Imports {
			if name, _ := strconv.Unquote(imp.Path.Value); name != "encoding/json" {
				continue
			}
			alias := "json"
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			ast.Inspect(file, func(n ast.Node) bool {
				var expr ast.Expr
				switch stmt := n.(type) {
				case *ast.AssignStmt:
					if len(stmt.Lhs) == 2 && len(stmt.Rhs) == 1 && isBlank(stmt.Lhs[1]) {
						expr = stmt.Rhs[0]
					}
				case *ast.ValueSpec:
					if len(stmt.Names) == 2 && len(stmt.Values) == 1 && isBlank(stmt.Names[1]) {
						expr = stmt.Values[0]
					}
				case *ast.ExprStmt:
					expr = stmt.X
				}
				call, ok := expr.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || (sel.Sel.Name != "Marshal" && sel.Sel.Name != "MarshalIndent") {
					return true
				}
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == alias && pkg.Obj == nil {
					t.Errorf("%s: handle JSON encoding errors before sending notifications", files.Position(call.Pos()))
				}
				return true
			})
		}
	}
}

func isBlank(expr ast.Expr) bool {
	id, ok := expr.(*ast.Ident)
	return ok && id.Name == "_"
}
