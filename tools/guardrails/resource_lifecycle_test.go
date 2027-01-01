package guardrails

import (
	"go/ast"
	"go/token"
	"strconv"
	"testing"
)

// Follow only direct assignments in enclosing blocks. Respect later
// assignments and shadowing instead of using a file-wide identifier match.
func localSource(expr ast.Expr, stack []ast.Node, pkg string) string {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	if !ok {
		return ""
	}
	var src string
	for _, stmt := range precedingStatements(stack, expr.Pos()) {
		a, ok := stmt.(*ast.AssignStmt)
		if !ok || len(a.Lhs) == 0 {
			continue
		}
		dst, ok := a.Lhs[0].(*ast.Ident)
		if !ok || dst.Name != id.Name {
			continue
		}
		src = ""
		if len(a.Rhs) == 1 {
			if call, ok := a.Rhs[0].(*ast.CallExpr); ok {
				src = importedCall(call, stack, pkg)
			}
		}
	}
	return src
}

func discardedWait(call *ast.CallExpr, stack []ast.Node) bool {
	method, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || method.Sel.Name != "Wait" || len(stack) == 0 {
		return false
	}
	switch parent := stack[len(stack)-1].(type) {
	case *ast.ExprStmt, *ast.GoStmt, *ast.DeferStmt:
	case *ast.AssignStmt:
		if len(parent.Lhs) != 1 || name(parent.Lhs[0]) != "_" {
			return false
		}
	default:
		return false
	}
	// Do not confuse exec.Cmd.Wait with sync.WaitGroup.Wait.
	source := localSource(method.X, stack, "os/exec")
	return source == "Command" || source == "CommandContext"
}

func deferredUnlock(stack []ast.Node, before token.Pos) bool {
	for _, stmt := range precedingStatements(stack, before) {
		if d, ok := stmt.(*ast.DeferStmt); ok {
			switch name(d.Call.Fun) {
			case "Unlock", "RUnlock":
				return true
			}
		}
	}
	return false
}

// A returned slice or map still aliases the shared field after unlock.
func sharedCollection(ret *ast.ReturnStmt, stack []ast.Node) bool {
	if len(ret.Results) != 1 {
		return false
	}
	field, ok := ast.Unparen(ret.Results[0]).(*ast.SelectorExpr)
	if !ok || !deferredUnlock(stack, ret.Pos()) {
		return false
	}
	for i := len(stack) - 1; i >= 0; i-- {
		n := stack[i]
		if _, ok := n.(*ast.FuncLit); ok {
			return false
		}
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) != 1 || len(fn.Recv.List[0].Names) != 1 ||
			fn.Type.Results == nil || len(fn.Type.Results.List) != 1 || name(field.X) != fn.Recv.List[0].Names[0].Name {
			continue
		}
		switch result := fn.Type.Results.List[0].Type.(type) {
		case *ast.ArrayType:
			return result.Len == nil
		case *ast.MapType:
			return true
		}
	}
	return false
}

// Restrict this to plain same-file package variables, avoiding nil checks
// on locals, struct fields and read-only fallback paths.
func lazyGlobal(branch *ast.IfStmt, stack []ast.Node) bool {
	test, ok := ast.Unparen(branch.Cond).(*ast.BinaryExpr)
	if !ok || test.Op != token.EQL || name(test.Y) != "nil" || branch.Init != nil {
		return false
	}
	id, ok := test.X.(*ast.Ident)
	if !ok || len(stack) == 0 || deferredUnlock(stack, branch.Pos()) {
		return false
	}
	file, ok := stack[0].(*ast.File)
	if !ok || !declaresGlobal(file, id.Name) {
		return false
	}
	for _, n := range stack {
		switch parent := n.(type) {
		case *ast.FuncDecl:
			if parent.Name.Name == "init" {
				return false
			}
		case *ast.CallExpr:
			if name(parent.Fun) == "Do" {
				return false
			}
		}
	}
	for _, stmt := range precedingStatements(stack, branch.Pos()) {
		a, ok := stmt.(*ast.AssignStmt)
		if ok && a.Tok == token.DEFINE {
			for _, dst := range a.Lhs {
				if name(dst) == id.Name {
					return false
				}
			}
		}
	}
	for _, stmt := range branch.Body.List {
		a, ok := stmt.(*ast.AssignStmt)
		if !ok || a.Tok != token.ASSIGN || len(a.Lhs) != 1 {
			continue
		}
		if dst, ok := a.Lhs[0].(*ast.Ident); ok && dst.Name == id.Name {
			return true
		}
	}
	return false
}

func declaresGlobal(file *ast.File, id string) bool {
	for _, decl := range file.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok || group.Tok != token.VAR {
			continue
		}
		for _, spec := range group.Specs {
			variable, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, v := range variable.Names {
				if v.Name == id {
					return true
				}
			}
		}
	}
	return false
}

func TestResourceLifecycle(t *testing.T) {
	checkLifecycle(t, "../../internal/scanner", []lifecycleRule{
		{"wait", "handle the child process exit error",
			"p := exec.CommandContext(ctx, tool); p.Wait()",
			"p := exec.CommandContext(ctx, tool); err := p.Wait(); wg.Wait()", matchNode(discardedWait)},
		{"snapshot", "copy shared collections before releasing their lock",
			"w.mu.Lock(); defer w.mu.Unlock(); return w.items",
			"w.mu.Lock(); defer w.mu.Unlock(); return slices.Clone(w.items)", matchNode(sharedCollection)},
		{"singleton", "synchronize lazy initialization of shared state",
			"if shared == nil { shared = new(State) }",
			"once.Do(func(){ shared = new(State) })", matchNode(lazyGlobal)},
	})
}

func excessiveReserve(call *ast.CallExpr, _ []ast.Node) bool {
	if name(call.Fun) != "SetMinPoolSize" || len(call.Args) != 1 {
		return false
	}
	n, err := strconv.ParseUint(name(call.Args[0]), 0, 64)
	return err == nil && n > 5
}

func TestAPIConnectionReserve(t *testing.T) {
	checkLifecycle(t, "../../api/internal/svc", []lifecycleRule{
		{"mongo", "keep the default minimum pool size at most five for small deployments",
			"options.Client().SetMinPoolSize(10)", "options.Client().SetMinPoolSize(5)",
			matchNode(excessiveReserve)},
	})
}

// A defer belongs to the surrounding function, even inside a loop or
// switch. An immediately invoked function has its own, shorter lifetime.
func deferredBodyInLoop(d *ast.DeferStmt, stack []ast.Node) bool {
	closeCall, ok := ast.Unparen(d.Call.Fun).(*ast.SelectorExpr)
	if !ok || closeCall.Sel.Name != "Close" || name(closeCall.X) != "Body" {
		return false
	}
	for i := len(stack) - 1; i >= 0; i-- {
		switch stack[i].(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return false
		case *ast.ForStmt, *ast.RangeStmt:
			return true
		}
	}
	return false
}

func TestRequestCleanup(t *testing.T) {
	for _, dir := range []string{"api", "pkg", "worker"} {
		t.Run(dir, func(t *testing.T) {
			checkLifecycle(t, "../../"+dir, []lifecycleRule{
				{"defer-body", "release response bodies before advancing the loop",
					"for range batch { if ok { defer r.Body.Close() } }",
					"for { func() { defer r.Body.Close() }(); break }; defer r.Body.Close()",
					matchNode(deferredBodyInLoop)},
			})
		})
	}
}

func discardedScheduleParse(call *ast.CallExpr, stack []ast.Node) bool {
	switch name(call.Fun) {
	case "Parse", "ParseStandard", "ParseDuration":
	default:
		return false
	}
	return discardedSecondResult(stack)
}

func discardedSecondResult(stack []ast.Node) bool {
	switch parent := stack[len(stack)-1].(type) {
	case *ast.AssignStmt:
		return len(parent.Rhs) == 1 && len(parent.Lhs) == 2 && name(parent.Lhs[1]) == "_"
	case *ast.ValueSpec:
		return len(parent.Values) == 1 && len(parent.Names) == 2 && parent.Names[1].Name == "_"
	case *ast.ExprStmt, *ast.GoStmt, *ast.DeferStmt:
		return true
	}
	return false
}

func TestScheduleParsing(t *testing.T) {
	checkLifecycle(t, "../../internal/scheduler", []lifecycleRule{
		{"parse-error", "handle parse errors before using a schedule or duration",
			"next, _ := parser.Parse(spec); next.Next(now)",
			"next, err := parser.Parse(spec); if err == nil { next.Next(now) }",
			matchNode(discardedScheduleParse)},
	})
}
