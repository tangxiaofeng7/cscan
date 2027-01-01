package guardrails

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Resolve explicit import aliases as well as the standard package names.
func importedCall(call *ast.CallExpr, stack []ast.Node, pkg string) string {
	sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || len(stack) == 0 {
		return ""
	}
	f, ok := stack[0].(*ast.File)
	if !ok {
		return ""
	}
	for _, imp := range f.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil || p != pkg {
			continue
		}
		alias := path.Base(p)
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		if name(sel.X) == alias {
			return sel.Sel.Name
		}
	}
	return ""
}

// Only direct statements before the node in the surrounding blocks are
// relevant. Skip branches that might not have run.
func precedingStatements(stack []ast.Node, before token.Pos) []ast.Stmt {
	var previous []ast.Stmt
	for _, ancestor := range stack {
		block, ok := ancestor.(*ast.BlockStmt)
		if !ok {
			continue
		}
		for _, stmt := range block.List {
			if stmt.End() > before {
				break
			}
			previous = append(previous, stmt)
		}
	}
	return previous
}

// Check the actual close operation, including ones in secondary shutdown
// paths. A sync.Once declaration elsewhere in the type is not sufficient.
func unguardedClose(call *ast.CallExpr, stack []ast.Node) bool {
	if name(call.Fun) != "close" || len(call.Args) != 1 {
		return false
	}
	channel, ok := ast.Unparen(call.Args[0]).(*ast.SelectorExpr)
	if !ok || (channel.Sel.Name != "stopChan" && channel.Sel.Name != "closeChan") {
		return false
	}
	for i := len(stack) - 1; i > 0; i-- {
		if _, ok := stack[i].(*ast.FuncLit); !ok {
			continue
		}
		parent, ok := stack[i-1].(*ast.CallExpr)
		if !ok || name(parent.Fun) != "Do" {
			return true
		}
		method, ok := ast.Unparen(parent.Fun).(*ast.SelectorExpr)
		if !ok {
			return true
		}
		once, ok := ast.Unparen(method.X).(*ast.SelectorExpr)
		return !ok || name(once.X) != name(channel.X) || !strings.HasSuffix(strings.ToLower(once.Sel.Name), "once")
	}
	return true
}

// Worker and task logs already have a console sink. An informational
// transport trace must not echo the inbound message a second time. A
// fallback that emits fields of a buffered record is a separate sink.
func duplicateLog(call *ast.CallExpr, stack []ast.Node) bool {
	if !strings.HasPrefix(name(call.Fun), "Info") {
		return false
	}
	for _, ancestor := range stack {
		fn, ok := ancestor.(*ast.FuncDecl)
		if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 {
			continue
		}
		receiver := fn.Recv.List[0].Type
		if ptr, ok := receiver.(*ast.StarExpr); ok {
			receiver = ptr.X
		}
		if !strings.HasSuffix(name(receiver), "Client") {
			return false
		}
		for _, arg := range call.Args {
			id, ok := ast.Unparen(arg).(*ast.Ident)
			if !ok {
				continue
			}
			switch strings.ToLower(id.Name) {
			case "message", "msg", "payload", "data":
				return true
			}
		}
	}
	return false
}

func consolePrint(call *ast.CallExpr, stack []ast.Node) bool {
	switch importedCall(call, stack, "fmt") {
	case "Print", "Println", "Printf":
		return true
	}
	return false
}

func TestWorkerLifecycle(t *testing.T) {
	checkLifecycle(t, "../../worker/internal/worker", []lifecycleRule{
		{"close-once", "use this owner's sync.Once for shutdown",
			"close(w.stopChan)", "w.stopOnce.Do(func(){close(w.stopChan)})", matchNode(unguardedClose)},
		{"log-echo", "do not repeat a log payload at transport level",
			"logx.Infof(format, level, message)", "logx.Infof(format, log.Level, log.Message)", matchNode(duplicateLog)},
		{"console", "use the application logger for worker diagnostics",
			"fmt.Printf(format, err)", "logx.Infof(format, err)", matchNode(consolePrint)},
	})
}

// recover must be called directly by a deferred function. A defer in an
// inner closure (or a handler in another goroutine) protects a different
// stack frame. Inspect the job boundary without running a job.
func handlesTaskPanic(body *ast.BlockStmt) bool {
	for _, stmt := range body.List {
		d, ok := stmt.(*ast.DeferStmt)
		if !ok {
			continue
		}
		handler, ok := ast.Unparen(d.Call.Fun).(*ast.FuncLit)
		if !ok {
			continue
		}
		found := false
		ast.Inspect(handler.Body, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.BlockStmt:
				return node == handler.Body
			case *ast.FuncLit, *ast.GoStmt, *ast.DeferStmt:
				return false
			case *ast.CallExpr:
				id, ok := ast.Unparen(node.Fun).(*ast.Ident)
				if ok && id.Name == "recover" && len(node.Args) == 0 {
					found = true
				}
			}
			return !found
		})
		if found {
			return true
		}
	}
	return false
}

func taskBoundaries(file *ast.File) []*ast.FuncDecl {
	var entries []*ast.FuncDecl
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "executeTask" || fn.Recv == nil || fn.Body == nil {
			continue
		}
		receiver := fn.Recv.List[0].Type
		if ptr, ok := receiver.(*ast.StarExpr); ok {
			receiver = ptr.X
		}
		if name(receiver) == "Worker" {
			entries = append(entries, fn)
		}
	}
	return entries
}

func TestTaskPanicBoundary(t *testing.T) {
	files := token.NewFileSet()
	for code, want := range map[string]bool{
		"defer func(){ if r := recover(); r != nil { report(r) } }()": true,
		"defer recover()":                            false,
		"defer func(){ logger.recover() }()":         false,
		"defer func(){ func(){ recover() }() }()":    false,
		"defer func(){ if debug { recover() } }()":   false,
		"go func(){ defer func(){ recover() }() }()": false,
		"if debug { defer func(){ recover() }() }":   false,
	} {
		fixture := "package p; func (w *Worker) executeTask() {" + code + "}"
		file, err := parser.ParseFile(files, "fixture.go", fixture, 0)
		if err != nil {
			t.Fatal(err)
		}
		entries := taskBoundaries(file)
		if len(entries) != 1 || handlesTaskPanic(entries[0].Body) != want {
			t.Errorf("unexpected recovery classification for %s", code)
		}
	}
	found := false
	for _, path := range productionFiles(t, "../../worker") {
		file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, fn := range taskBoundaries(file) {
			found = true
			if !handlesTaskPanic(fn.Body) {
				t.Errorf("%s: missing per-task panic recovery", files.Position(fn.Pos()))
			}
		}
	}
	if !found {
		t.Fatal("review the worker entry point after moving or renaming Worker.executeTask")
	}
}

type lifecycleRule struct {
	id, hint, bad, good string
	reject              func(ast.Node, []ast.Node) bool
}

func matchNode[T ast.Node](check func(T, []ast.Node) bool) func(ast.Node, []ast.Node) bool {
	return func(node ast.Node, stack []ast.Node) bool {
		target, ok := node.(T)
		return ok && check(target, stack)
	}
}

func checkLifecycle(t *testing.T, dir string, rules []lifecycleRule) {
	t.Helper()
	files := token.NewFileSet()
	parse := func(path string, src any) *ast.File {
		t.Helper()
		f, err := parser.ParseFile(files, path, src, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	var production []*ast.File
	for _, path := range productionFiles(t, dir) {
		production = append(production, parse(path, nil))
	}
	for _, tc := range rules {
		t.Run(tc.id, func(t *testing.T) {
			check := func(f *ast.File) []token.Position {
				var problems []token.Position
				ast.PreorderStack(f, nil, func(node ast.Node, stack []ast.Node) bool {
					if tc.reject(node, stack) {
						problems = append(problems, files.Position(node.Pos()))
					}
					return true
				})
				return problems
			}
			for code, want := range map[string]int{tc.bad: 1, tc.good: 0} {
				fixture := parse("fixture.go", `package p
import ("fmt"; "context"; "os"; "os/exec"; "path/filepath"; "time"; browser "github.com/chromedp/chromedp")
var shared *State
func(w *WorkerWSClient) f() []int {`+code+"}")
				if got := check(fixture); len(got) != want {
					t.Fatalf("unexpected classification for %s", code)
				}
			}
			for _, f := range production {
				for _, pos := range check(f) {
					t.Errorf("%s: %s", pos, tc.hint)
				}
			}
		})
	}
}

func productionFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		base := entry.Name()
		ignored := strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_")
		if entry.IsDir() {
			if p != dir && (ignored || base == "vendor" || base == "testdata") {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() && !ignored && strings.HasSuffix(base, ".go") && !strings.HasSuffix(base, "_test.go") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no production files in %s", dir)
	}
	return files
}

func TestProductionFilesIncludeSubpackages(t *testing.T) {
	root := t.TempDir()
	for _, rel := range []string{
		"pkg/sub/core_windows.go", "pkg/sub/core_test.go", "pkg/testdata/bad.go",
		"vendor/lib/lib.go", ".cache/cached.go", "_hidden/src.go", "_ignored.go", "README.md",
	} {
		file := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if files := productionFiles(t, root); len(files) != 1 || files[0] != filepath.Join(root, "pkg/sub/core_windows.go") {
		t.Fatalf("unexpected production files: %v", files)
	}
}
