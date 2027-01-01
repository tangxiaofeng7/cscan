package guardrails

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// Draft inputs are not observations. Follow local helper calls from
// exported builder methods, including closures and helpers in other files.
// The original fix deliberately left an unused writer in the same package.
func draftInventoryWrites(files ...*ast.File) []token.Pos {
	local := make(map[string][]*ast.FuncDecl)
	var queue []*ast.FuncDecl
	for _, file := range files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			if fn.Recv != nil {
				if receiverName(fn.Recv.List[0].Type) != "TaskBuilder" {
					continue
				}
				if fn.Name.IsExported() {
					queue = append(queue, fn)
				}
			}
			local[fn.Name.Name] = append(local[fn.Name.Name], fn)
		}
	}
	visited := make(map[*ast.FuncDecl]bool)
	var problems []token.Pos
	for len(queue) != 0 {
		fn := queue[0]
		queue = queue[1:]
		if visited[fn] {
			continue
		}
		visited[fn] = true
		for n := range ast.Preorder(fn.Body) {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				continue
			}
			queue = append(queue, local[name(call.Fun)]...)
			method, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
			if !ok {
				continue
			}
			storage := name(method.X)
			if id, ok := ast.Unparen(method.X).(*ast.Ident); ok && id.Obj != nil {
				if arg, ok := id.Obj.Decl.(*ast.Field); ok {
					storage = receiverName(arg.Type)
				}
			}
			if !strings.EqualFold(storage, "AssetModel") {
				continue
			}
			for _, verb := range []string{"Insert", "Update", "Upsert", "Save", "BulkWrite", "Replace"} {
				if strings.HasPrefix(method.Sel.Name, verb) {
					problems = append(problems, call.Pos())
					break
				}
			}
		}
	}
	return problems
}

func receiverName(expr ast.Expr) string {
	if star, ok := ast.Unparen(expr).(*ast.StarExpr); ok {
		expr = star.X
	}
	return name(expr)
}

func TestDraftInventoryBoundary(t *testing.T) {
	positions := token.NewFileSet()
	parse := func(file string, src any) *ast.File {
		t.Helper()
		f, err := parser.ParseFile(positions, file, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	helper := parse("helper.go", `package p
func (b *TaskBuilder) write(store *model.AssetModel) { store.Insert(ctx, input); b.nested() }
func (b *TaskBuilder) nested() { b.write(store) }`)
	for statement, want := range map[string]int{
		"go func() { other.write(store) }()":         1,
		"b.svc.AssetModel.InsertIfAbsent(ctx, item)": 1,
		"b.svc.AssetModel.FindById(ctx, id)":         0,
		"b.svc.TaskModel.Insert(ctx, task)":          0,
	} {
		main := parse("main.go", "package p\nfunc (b *TaskBuilder) Prepare() {"+statement+"}")
		if got := len(draftInventoryWrites(main, helper)); got != want {
			t.Fatalf("draft %s: got %d findings, want %d", statement, got, want)
		}
	}
	var files []*ast.File
	for _, path := range productionFiles(t, "../../api/internal/logic/common") {
		files = append(files, parse(path, nil))
	}
	for _, pos := range draftInventoryWrites(files...) {
		t.Errorf("%s: keep unconfirmed draft inputs out of inventory", positions.Position(pos))
	}
}
