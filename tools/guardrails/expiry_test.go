package guardrails

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strconv"
	"strings"
	"testing"

	lua "github.com/yuin/gopher-lua/ast"
	"github.com/yuin/gopher-lua/parse"
)

// A zero go-redis expiration persists a key indefinitely. Limit this rule
// to known transient keys. Settings and installation keys are durable.
func permanentStatus(call *ast.CallExpr, stack []ast.Node) bool {
	switch name(call.Fun) {
	case "Set", "SetNX", "SetXX":
	default:
		return false
	}
	if len(call.Args) != 4 || name(call.Args[3]) != "0" {
		return false
	}
	key := ast.Unparen(call.Args[1])
	prior := precedingStatements(stack, call.Pos())
	for i := len(prior) - 1; i >= 0; i-- {
		id, ok := key.(*ast.Ident)
		if !ok {
			break
		}
		assign, ok := prior[i].(*ast.AssignStmt)
		if ok && len(assign.Lhs) == 1 && name(assign.Lhs[0]) == id.Name && len(assign.Rhs) == 1 {
			key = ast.Unparen(assign.Rhs[0])
		}
	}
	if sprintf, ok := key.(*ast.CallExpr); ok && len(sprintf.Args) > 0 && importedCall(sprintf, stack, "fmt") == "Sprintf" {
		key = ast.Unparen(sprintf.Args[0])
	}
	for {
		add, ok := key.(*ast.BinaryExpr)
		if !ok || add.Op != token.ADD {
			break
		}
		key = ast.Unparen(add.X)
	}
	switch name(key) {
	case "taskStatusKeyPrefix", "taskProgressKeyPrefix", "taskInfoKeyPrefix":
		return true
	}
	s, _ := strconv.Unquote(name(key))
	return strings.HasPrefix(s, "cscan:task:status:") || strings.HasPrefix(s, "cscan:task:progress:") ||
		strings.HasPrefix(s, "cscan:task:info:")
}

// The scheduler also stores transient state inside Redis scripts. Read
// the parser's syntax tree, never load or run a script. The Lua AST has
// no visitor, so walk its exported children including nested functions.
func walkLua(value reflect.Value, visit func(*lua.FuncCallExpr)) {
	if !value.IsValid() || !value.CanInterface() {
		return
	}
	switch value.Kind() {
	case reflect.Interface:
		walkLua(value.Elem(), visit)
	case reflect.Pointer:
		if call, ok := value.Interface().(*lua.FuncCallExpr); ok && call != nil {
			visit(call)
		}
		walkLua(value.Elem(), visit)
	case reflect.Struct:
		for i := range value.NumField() {
			walkLua(value.Field(i), visit)
		}
	case reflect.Slice:
		for i := range value.Len() {
			walkLua(value.Index(i), visit)
		}
	}
}

func luaString(expr lua.Expr) string {
	if s, ok := expr.(*lua.StringExpr); ok {
		return strings.ToUpper(s.Value)
	}
	return ""
}

func expiryViolations(script string) ([]int, error) {
	tree, err := parse.Parse(strings.NewReader(script), "redis script")
	if err != nil {
		return nil, err
	}
	var lines []int
	walkLua(reflect.ValueOf(tree), func(call *lua.FuncCallExpr) {
		attr, ok := call.Func.(*lua.AttrGetExpr)
		if !ok || len(call.Args) < 3 || (luaString(attr.Key) != "CALL" && luaString(attr.Key) != "PCALL") {
			return
		}
		object, ok := attr.Object.(*lua.IdentExpr)
		if !ok || object.Value != "redis" {
			return
		}
		switch luaString(call.Args[0]) {
		case "SET":
			// Only options after the key and value can set a TTL.
			for i := 3; i+1 < len(call.Args); i++ {
				switch luaString(call.Args[i]) {
				case "EX", "PX", "EXAT", "PXAT":
					return
				}
			}
		case "SETNX":
			// This command always creates a permanent key.
		default:
			return
		}
		lines = append(lines, call.Line())
	})
	return lines, nil
}

func TestTransientStateExpiry(t *testing.T) {
	for _, dir := range []string{"api", "internal/scheduler", "worker"} {
		t.Run(dir, func(t *testing.T) {
			checkLifecycle(t, "../../"+dir, []lifecycleRule{
				{"missing-ttl", "temporary state must have an expiration",
					`key := "cscan:task:status:" + id; r.Set(ctx, key, value, 0)`,
					`r.Set(ctx, "cscan:task:status:"+id, value, ttl); r.Set(ctx, setting, value, 0)`,
					matchNode(permanentStatus)},
			})
		})
	}
	t.Run("scripts", func(t *testing.T) {
		for _, tc := range []struct {
			code string
			want int
		}{
			{`if active then redis.call("SET", k, "EX") end -- 'PX' is not an option`, 1},
			{"redis.pcall('set', k, fn(a, b),\n'NX', 'px', ttl)", 0},
			{`redis.call('SETNX', k, v); redis.call('SET', k, v, 'NX')`, 2},
			{`redis.call("SETEX", k, ttl, v); other.call("SET", k, v)`, 0},
		} {
			if lines, err := expiryViolations(tc.code); err != nil || len(lines) != tc.want {
				t.Fatalf("check fixture %q: lines %v, error %v", tc.code, lines, err)
			}
		}
		files := token.NewFileSet()
		checked := 0
		for _, path := range productionFiles(t, "../../internal/scheduler") {
			file, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			for node := range ast.Preorder(file) {
				call, ok := node.(*ast.CallExpr)
				if !ok || name(call.Fun) != "NewScript" || len(call.Args) != 1 {
					continue
				}
				src, err := strconv.Unquote(name(call.Args[0]))
				if err != nil {
					t.Errorf("%s: expected a reviewable Redis script literal", files.Position(call.Pos()))
					continue
				}
				lines, err := expiryViolations(src)
				if err != nil {
					t.Errorf("%s: %v", files.Position(call.Pos()), err)
				}
				for _, line := range lines {
					t.Errorf("%s: Redis script line %d stores temporary state without expiry", files.Position(call.Pos()), line)
				}
				checked++
			}
		}
		if checked == 0 {
			t.Fatal("no scheduler scripts found")
		}
	})
}
