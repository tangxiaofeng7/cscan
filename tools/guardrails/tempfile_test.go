package guardrails

import (
	"go/ast"
	"testing"
)

// Restrict findings to actual writes. A read of a shared file or a
// persistent path under an application-owned directory is not a temp leak.
func unsafeTempWrite(write *ast.CallExpr, stack []ast.Node) bool {
	switch importedCall(write, stack, "os") {
	case "WriteFile", "Create":
	default:
		return false
	}
	if len(write.Args) == 0 {
		return false
	}
	var body *ast.BlockStmt
	for _, parent := range stack {
		switch fn := parent.(type) {
		case *ast.FuncDecl:
			body = fn.Body
		case *ast.FuncLit:
			body = fn.Body
		}
	}
	if body == nil {
		return false
	}
	// Track one local directory and one filename, including a conditional
	// fallback to os.TempDir. Do not borrow cleanup from a sibling function.
	isTemp := func(expr ast.Expr) bool {
		call, ok := ast.Unparen(expr).(*ast.CallExpr)
		return ok && importedCall(call, stack, "os") == "TempDir"
	}
	dirs := map[string]bool{}
	path := ast.Unparen(write.Args[0])
	id, named := path.(*ast.Ident)
	removed := false
	ast.Inspect(body, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.AssignStmt:
			if n.Pos() >= write.Pos() || len(n.Lhs) != 1 || len(n.Rhs) != 1 {
				break
			}
			dst, ok := n.Lhs[0].(*ast.Ident)
			if !ok {
				break
			}
			if isTemp(n.Rhs[0]) {
				dirs[dst.Name] = true
			}
			if named && dst.Name == id.Name {
				path = ast.Unparen(n.Rhs[0])
			}
		case *ast.DeferStmt:
			if named {
				for inner := range ast.Preorder(n.Call) {
					call, ok := inner.(*ast.CallExpr)
					if ok && importedCall(call, stack, "os") == "Remove" && len(call.Args) == 1 {
						arg, ok := ast.Unparen(call.Args[0]).(*ast.Ident)
						removed = removed || ok && arg.Name == id.Name
					}
				}
			}
		}
		return true
	})
	join, ok := path.(*ast.CallExpr)
	if !ok || importedCall(join, stack, "path/filepath") != "Join" || len(join.Args) != 2 {
		return false
	}
	if !isTemp(join.Args[0]) && !dirs[name(join.Args[0])] {
		return false
	}
	_, fixed := ast.Unparen(join.Args[1]).(*ast.BasicLit)
	return fixed || !removed
}

func TestTemporaryFileOwnership(t *testing.T) {
	for _, dir := range []string{"api", "internal", "pkg", "worker"} {
		t.Run(dir, func(t *testing.T) {
			checkLifecycle(t, "../../"+dir, []lifecycleRule{
				{"shared-name", "create private temporary files with os.CreateTemp",
					`dir := os.TempDir(); p := filepath.Join(dir, "fixed"); defer os.Remove(p); os.WriteFile(p, data, 0600)`,
					`p := filepath.Join(configDir, "settings"); os.WriteFile(p, data, 0600)`,
					matchNode(unsafeTempWrite)},
				{"cleanup", "arrange cleanup of locally generated temporary files",
					`if fallback { d = os.TempDir() }; p := filepath.Join(d, unique()); defer os.Remove(other); os.Create(p)`,
					`p := filepath.Join(os.TempDir(), unique()); defer func(){ os.Remove(p) }(); os.Create(p)`,
					matchNode(unsafeTempWrite)},
			})
		})
	}
}
