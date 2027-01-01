package guardrails

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"testing"
)

// Marshal errors must be handled before the bytes leave the process.
// Collect statements, not lines, so reformatting and import aliases work.
func discardedEncodings(file *ast.File, report func(token.Pos, string, string)) {
	ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || !discardedSecondResult(stack) {
			return true
		}
		switch importedCall(call, stack, "encoding/json") {
		case "Marshal", "MarshalIndent":
		default:
			return true
		}
		fn, dst := "", ""
		for _, parent := range stack {
			if decl, ok := parent.(*ast.FuncDecl); ok {
				fn = decl.Name.Name
			}
		}
		if stmt, ok := stack[len(stack)-1].(*ast.AssignStmt); ok {
			dst = name(stmt.Lhs[0])
		}
		report(call.Pos(), fn, dst)
		return true
	})
}

func TestScheduleEncoding(t *testing.T) {
	// Existing debt is limited to these exact destinations, at most once
	// each. Removing a finding must also remove its exception. No file or
	// function is exempt from the check as a whole.
	type site struct{ file, function, variable string }
	known := map[site]bool{
		{"chunk_manager.go", "CreateChunkedTask", "chunkConfigBytes"}:   true,
		{"cron.go", "executeTask", "spaceExecData"}:                     true,
		{"cron.go", "executeTask", "cronExecData"}:                      true,
		{"task_transitions.go", "FinalizeStoppedTask", "completedData"}: true,
		{"task_transitions.go", "updateLeasedTask", "completedData"}:    true,
	}
	const dir = "../../internal/scheduler"
	files := token.NewFileSet()
	for _, path := range productionFiles(t, dir) {
		file, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			t.Fatal(err)
		}
		discardedEncodings(file, func(pos token.Pos, fn, dst string) {
			key := site{relative, fn, dst}
			if !known[key] {
				t.Errorf("%s: handle JSON encoding errors before storing or forwarding bytes", files.Position(pos))
			}
			delete(known, key)
		})
	}
	for key := range known {
		t.Errorf("remove the obsolete JSON exception for %v", key)
	}
}

func TestDiscardedEncodings(t *testing.T) {
	for _, tc := range []struct {
		code string
		want int
	}{
		{"data, _ := codec.Marshal(value)", 1},
		{"var data, _ = codec.MarshalIndent(value, prefix, indent)", 1},
		{"codec.Marshal(value); go codec.Marshal(value); defer codec.Marshal(value)", 3},
		{"data, err := codec.Marshal(value); if err != nil { return }", 0},
		{"data, _ := unrelated.Marshal(value)", 0},
	} {
		source := "package sample\nimport codec \"encoding/json\"\nfunc save() {" + tc.code + "}"
		file, err := parser.ParseFile(token.NewFileSet(), "fixture.go", source, 0)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		discardedEncodings(file, func(token.Pos, string, string) { count++ })
		if count != tc.want {
			t.Errorf("%s: got %d findings, want %d", tc.code, count, tc.want)
		}
	}
}
