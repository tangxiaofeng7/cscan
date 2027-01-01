package privacy

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// Parse only the source. Do not import the application or evaluate its arguments.
func TestFingerprintDiagnosticLogPrivacy(t *testing.T) {
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, "../../api/internal/logic/fingerprintlogic.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, loggers := imports(file)
	for node := range ast.Preorder(file) {
		call, ok := node.(*ast.CallExpr)
		if ok && isLog(call, loggers) && !privateDiagnostic(call) {
			t.Errorf("%s: use a literal diagnostic with counts, flags, elapsed time or error types only", files.Position(call.Pos()))
		}
	}
}

// Keep verb and argument positions aligned. A mixed "%T %v" must not give
// the second argument a type-only exemption. Reject dynamic widths and indexes.
func privateDiagnostic(call *ast.CallExpr) bool {
	if len(call.Args) == 0 || call.Ellipsis.IsValid() {
		return false
	}
	lit, ok := ast.Unparen(call.Args[0]).(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return false
	}
	method := name(call.Fun)
	args := call.Args[1:]
	if !strings.HasSuffix(method, "f") {
		return len(args) == 0
	}
	format, err := strconv.Unquote(lit.Value)
	if err != nil {
		return false
	}
	for {
		_, tail, found := strings.Cut(format, "%")
		if !found {
			return len(args) == 0
		}
		if tail == "" {
			return false
		}
		verb := tail[0]
		format = tail[1:]
		if verb == '%' {
			continue
		}
		if len(args) == 0 {
			return false
		}
		if verb == 'T' {
			if method != "Errorf" {
				return false
			}
		} else if !strings.ContainsRune("dtvs", rune(verb)) || !diagnosticScalar(ast.Unparen(args[0])) {
			return false
		}
		args = args[1:]
	}
}

// A numeric verb alone is insufficient: fmt includes the value on a type
// mismatch. Check declarations rather than trusting names like "count".
func diagnosticScalar(expr ast.Expr) bool {
	if id, ok := expr.(*ast.Ident); ok && id.Obj != nil {
		if decl, ok := id.Obj.Decl.(*ast.ValueSpec); ok && decl.Type != nil {
			switch name(decl.Type) {
			case "bool", "int", "int32", "int64", "uint", "uint32", "uint64":
				return true
			}
		}
		if source := initializer(id); source != nil {
			expr = source
		}
	}
	switch v := expr.(type) {
	case *ast.BasicLit:
		return v.Kind == token.INT
	case *ast.Ident:
		return v.Obj == nil && (v.Name == "true" || v.Name == "false")
	case *ast.CallExpr:
		id, ok := v.Fun.(*ast.Ident)
		return len(v.Args) == 1 && ((ok && id.Name == "len" && id.Obj == nil) || selector(v.Fun, "time", "Since"))
	}
	return false
}
