package guardrails

import (
	"go/ast"
	"go/token"
	"strings"
	"testing"
)

const browserPkg = "github.com/chromedp/chromedp"

// A request ending must not close the allocator and a tab at the same time.
func requestOwnedAllocator(call *ast.CallExpr, stack []ast.Node) bool {
	if importedCall(call, stack, browserPkg) != "NewExecAllocator" {
		return false
	}
	if len(call.Args) == 0 {
		return true
	}
	parent, ok := ast.Unparen(call.Args[0]).(*ast.CallExpr)
	if !ok {
		return true
	}
	switch importedCall(parent, stack, "context") {
	case "Background", "WithoutCancel":
		return false
	}
	return true
}

// Catch the historical second failure: an independent allocator, but a
// local timeout context passed to the child session. Bound the wait outside
// that session instead. This rule follows direct assignments in the function.
func timedBrowserSession(call *ast.CallExpr, stack []ast.Node) bool {
	if importedCall(call, stack, browserPkg) != "NewContext" {
		return false
	}
	if len(call.Args) == 0 {
		return true
	}
	method := localSource(call.Args[0], stack, "context")
	return strings.HasPrefix(method, "WithTimeout") || strings.HasPrefix(method, "WithDeadline")
}

// These options have the correct Go type for NewContext, but chromedp
// panics if the parent already owns a browser. Keep them at an explicit
// allocation boundary. Options for individual tabs remain valid anywhere.
func browserOptionsOnChild(call *ast.CallExpr, stack []ast.Node) bool {
	if importedCall(call, stack, browserPkg) != "NewContext" || len(call.Args) < 2 {
		return false
	}
	source := func(expr ast.Expr, pkg string) string {
		if fn, ok := ast.Unparen(expr).(*ast.CallExpr); ok {
			return importedCall(fn, stack, pkg)
		}
		return localSource(expr, stack, pkg)
	}
	switch source(call.Args[0], browserPkg) {
	case "NewExecAllocator", "NewRemoteAllocator":
		return false
	}
	switch source(call.Args[0], "context") {
	case "Background", "TODO":
		return false
	}
	for _, option := range call.Args[1:] {
		switch source(option, browserPkg) {
		case "WithBrowserOption", "WithErrorf", "WithLogf", "WithDebugf":
			return true
		}
	}
	return false
}

// A send in the select acquires the slot. Its matching deferred receive
// must be in the same case so cancellation cannot release a different slot.
func unboundedCapture(call *ast.CallExpr, stack []ast.Node) bool {
	// captureFullPage sends the protocol command itself, so the rule follows its callers too.
	if importedCall(call, stack, browserPkg) != "FullScreenshot" && name(call.Fun) != "captureFullPage" {
		return false
	}
	for _, stmt := range precedingStatements(stack, call.Pos()) {
		sel, ok := stmt.(*ast.SelectStmt)
		if !ok {
			continue
		}
		for _, clause := range sel.Body.List {
			if arm, ok := clause.(*ast.CommClause); ok && releasesSlot(arm) {
				return false
			}
		}
	}
	return true
}

func releasesSlot(arm *ast.CommClause) bool {
	send, ok := arm.Comm.(*ast.SendStmt)
	if !ok || name(send.Chan) == "" {
		return false
	}
	for _, stmt := range arm.Body {
		d, ok := stmt.(*ast.DeferStmt)
		if !ok {
			continue
		}
		for child := range ast.Preorder(d.Call.Fun) {
			recv, ok := child.(*ast.UnaryExpr)
			if ok && recv.Op == token.ARROW && name(recv.X) == name(send.Chan) {
				return true
			}
		}
	}
	return false
}

func TestBrowserLifecycle(t *testing.T) {
	checkLifecycle(t, "../../internal/scanner", []lifecycleRule{
		{"allocator", "detach shared browser allocator from request cancellation",
			"browser.NewExecAllocator(ctx)", "browser.NewExecAllocator(context.Background())", matchNode(requestOwnedAllocator)},
		{"timeout", "avoid deadline-driven session shutdown",
			"ctx, cancel := context.WithTimeout(root, budget); browser.NewContext(ctx)",
			"ctx, cancel := context.WithTimeout(root, budget); browser.NewContext(root)", matchNode(timedBrowserSession)},
		{"browser-options", "configure browser options on a fresh allocator, not an existing session",
			"browser.NewContext(session, browser.WithErrorf(log))",
			"root, cancel := browser.NewExecAllocator(ctx); browser.NewContext(root, browser.WithErrorf(log))",
			matchNode(browserOptionsOnChild)},
		{"option-alias", "configure logging when the browser is allocated",
			"option := browser.WithDebugf(log); browser.NewContext(session, option)",
			"browser.NewContext(session, browser.WithTargetID(id)); browser.NewContext(context.Background(), browser.WithLogf(log))",
			matchNode(browserOptionsOnChild)},
		{"limit", "acquire a capture slot and defer release before using the browser",
			"select {case slots <- token: defer func(){<-other}()}; browser.FullScreenshot(&buf, 90)",
			"select {case slots <- token: defer func(){<-slots}()}; browser.FullScreenshot(&buf, 90)", matchNode(unboundedCapture)},
		{"limit-helper", "acquire a capture slot and defer release before using the browser",
			"captureFullPage(ctx, tab)",
			"select {case slots <- token: defer func(){<-slots}()}; captureFullPage(ctx, tab)", matchNode(unboundedCapture)},
	})
}
