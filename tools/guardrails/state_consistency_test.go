package guardrails

import (
	"go/ast"
	"go/token"
	"strconv"
	"testing"
	"time"
)

// Compare field paths, including the receiver. Reading a different record
// or a similarly named field is not a fallback for the first value.
func sameStatePath(a, b ast.Expr) bool {
	switch x := ast.Unparen(a).(type) {
	case *ast.Ident:
		y, ok := ast.Unparen(b).(*ast.Ident)
		return ok && x.Name == y.Name
	case *ast.SelectorExpr:
		y, ok := ast.Unparen(b).(*ast.SelectorExpr)
		return ok && x.Sel.Name == y.Sel.Name && sameStatePath(x.X, y.X)
	}
	return false
}

// The stored CreateTime is a local wall clock. RFC3339 is also accepted
// by older readers, but has an explicit offset and cannot read that value.
// Check direct calls in the same conditional chain, in either order.
func incompatibleStateTime(call *ast.CallExpr, stack []ast.Node) bool {
	if len(call.Args) < 2 || name(call.Args[1]) != "CreateTime" {
		return false
	}
	switch importedCall(call, stack, "time") {
	case "Parse", "ParseInLocation":
	default:
		return false
	}
	field, ok := ast.Unparen(call.Args[1]).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	acceptsLocal := func(candidate *ast.CallExpr) bool {
		if len(candidate.Args) != 3 || importedCall(candidate, stack, "time") != "ParseInLocation" ||
			!sameStatePath(candidate.Args[1], field) {
			return false
		}
		pkg := ast.Unparen(candidate.Fun).(*ast.SelectorExpr).X
		local, ok := ast.Unparen(candidate.Args[2]).(*ast.SelectorExpr)
		if !ok || local.Sel.Name != "Local" || !sameStatePath(local.X, pkg) {
			return false
		}
		if layout, ok := ast.Unparen(candidate.Args[0]).(*ast.SelectorExpr); ok {
			return layout.Sel.Name == "DateTime" && sameStatePath(layout.X, pkg)
		}
		layout, err := strconv.Unquote(name(candidate.Args[0]))
		return err == nil && layout == time.DateTime
	}
	if acceptsLocal(call) {
		return false
	}
	// Limit the rule to known incompatible layouts. A helper or a
	// project-specific layout constant needs independent review.
	layout := name(call.Args[0])
	if literal, err := strconv.Unquote(layout); err == nil {
		layout = literal
	}
	switch layout {
	case "RFC3339", "RFC3339Nano", time.RFC3339, time.RFC3339Nano, "DateTime", time.DateTime:
	default:
		return false
	}
	for i := len(stack) - 1; i >= 0; i-- {
		switch branch := stack[i].(type) {
		case *ast.BlockStmt, *ast.FuncLit:
			return true
		case *ast.IfStmt:
			for i > 0 {
				parent, ok := stack[i-1].(*ast.IfStmt)
				if !ok || parent.Else != branch {
					break
				}
				branch = parent
				i--
			}
			for ; branch != nil; branch, _ = branch.Else.(*ast.IfStmt) {
				if branch.Init == nil {
					continue
				}
				for n := range ast.Preorder(branch.Init) {
					if parse, ok := n.(*ast.CallExpr); ok && acceptsLocal(parse) {
						return false
					}
				}
			}
			return true
		}
	}
	return true
}

// A local fallback after the remote increment failed is different from
// using the stale snapshot on the success path. Require the error checked
// here to come from the increment on the retry key, not an unrelated call.
func failedRetryIncrement(pos token.Pos, stack []ast.Node) bool {
	for i := len(stack) - 1; i >= 0; i-- {
		if _, closure := stack[i].(*ast.FuncLit); closure {
			return false
		}
		branch, ok := stack[i].(*ast.IfStmt)
		if !ok || pos < branch.Body.Pos() || pos > branch.Body.End() {
			continue
		}
		test, ok := ast.Unparen(branch.Cond).(*ast.BinaryExpr)
		if !ok || test.Op != token.NEQ || name(test.Y) != "nil" {
			continue
		}
		prior := append(precedingStatements(stack[:i], branch.Pos()), branch.Init)
		for j := len(prior) - 1; j >= 0; j-- {
			assign, ok := prior[j].(*ast.AssignStmt)
			if !ok {
				continue
			}
			for k, lhs := range assign.Lhs {
				if !sameStatePath(lhs, test.X) {
					continue
				}
				if k != 1 || len(assign.Rhs) != 1 {
					return false
				}
				result, ok := ast.Unparen(assign.Rhs[0]).(*ast.CallExpr)
				if !ok || name(result.Fun) != "Result" {
					return false
				}
				method, ok := ast.Unparen(result.Fun).(*ast.SelectorExpr)
				if !ok {
					return false
				}
				inc, ok := ast.Unparen(method.X).(*ast.CallExpr)
				if !ok || (name(inc.Fun) != "Incr" && name(inc.Fun) != "IncrBy") || len(inc.Args) < 2 {
					return false
				}
				key, ok := ast.Unparen(inc.Args[1]).(*ast.CallExpr)
				return ok && name(key.Fun) == "retryCountKey"
			}
		}
	}
	return false
}

// A shared execution snapshot may be stale by the time it is saved.
// Reading its counter as a lower bound or copying an atomic result is OK.
func localRetryIncrement(n ast.Node, stack []ast.Node) bool {
	counter := func(expr ast.Expr) bool {
		field, ok := ast.Unparen(expr).(*ast.SelectorExpr)
		return ok && field.Sel.Name == "RetryCount"
	}
	switch stmt := n.(type) {
	case *ast.IncDecStmt:
		return stmt.Tok == token.INC && counter(stmt.X) && !failedRetryIncrement(n.Pos(), stack)
	case *ast.AssignStmt:
		for i, lhs := range stmt.Lhs {
			if !counter(lhs) || i >= len(stmt.Rhs) {
				continue
			}
			if stmt.Tok == token.ADD_ASSIGN {
				return !failedRetryIncrement(n.Pos(), stack)
			}
			add, ok := ast.Unparen(stmt.Rhs[i]).(*ast.BinaryExpr)
			if ok && add.Op == token.ADD && (sameStatePath(add.X, lhs) || sameStatePath(add.Y, lhs)) {
				return !failedRetryIncrement(n.Pos(), stack)
			}
		}
	}
	return false
}

func TestStateConsistency(t *testing.T) {
	checkLifecycle(t, "../../internal/scheduler", []lifecycleRule{
		{"stored-time", "support the local timestamp written to CreateTime",
			`if a, err := time.Parse(time.RFC3339, row.CreateTime); err == nil {} else if b, err := time.ParseInLocation(time.DateTime, other.CreateTime, time.Local); err == nil {}`,
			`if a, err := time.Parse(time.RFC3339, row.CreateTime); err == nil {} else if b, err := time.ParseInLocation(time.DateTime, row.CreateTime, time.Local); err == nil {}`,
			matchNode(incompatibleStateTime)},
		{"retry-count", "do not increment RetryCount on a shared snapshot",
			`state.RetryCount = 1 + (state.RetryCount)`,
			`state.RetryCount = int(newCount); local := state.RetryCount + 1`,
			localRetryIncrement},
		{"retry-error", "only fall back locally after the corresponding atomic increment failed",
			`if n, err := db.Incr(ctx, otherKey(id)).Result(); err != nil { state.RetryCount += 1 }`,
			`if n, err := db.Incr(ctx, key.retryCountKey(id)).Result(); err != nil { state.RetryCount++ }`,
			localRetryIncrement},
	})
}
