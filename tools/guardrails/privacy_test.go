// Package guardrails checks concrete unsafe Go constructs, including files
// excluded by the current platform's build tags. It does not run API code.
package guardrails

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func name(expr ast.Expr) string {
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.BasicLit:
		return e.Value
	}
	return ""
}

func workerKey(expr ast.Expr) bool {
	switch strings.ToLower(name(expr)) {
	case "installkey", "workerdefaultkey", "providedkey":
		return true
	}
	return false
}

func keyComparison(n ast.Node) bool {
	e, ok := n.(*ast.BinaryExpr)
	if !ok || (e.Op != token.EQL && e.Op != token.NEQ) {
		return false
	}
	populated := func(x ast.Expr) bool {
		v := name(x)
		return v != `""` && v != "``" && v != "nil"
	}
	return workerKey(e.X) && populated(e.Y) || workerKey(e.Y) && populated(e.X)
}

var logMethod = regexp.MustCompile(`^(Info|Warn|Debug|Error|Fatal|Panic|Print|Println|Fprint|Fprintln|Log|Slow|Stat)[fwv]?$`)

func keyInLog(n ast.Node) bool {
	call, ok := n.(*ast.CallExpr)
	if !ok || !logMethod.MatchString(name(call.Fun)) {
		return false
	}
	for _, arg := range call.Args {
		for child := range ast.Preorder(arg) {
			if id, ok := child.(*ast.Ident); ok && (workerKey(id) || id.Name == "storedKey") {
				return true
			}
		}
	}
	return false
}

func tokenFromURL(n ast.Node) bool {
	isToken := func(arg ast.Expr) bool {
		key, err := strconv.Unquote(name(arg))
		return err == nil && (strings.EqualFold(key, "token") || strings.EqualFold(key, "access_token"))
	}
	isQuery := func(expr ast.Expr) bool {
		call, ok := ast.Unparen(expr).(*ast.CallExpr)
		return ok && name(call.Fun) == "Query" && len(call.Args) == 0
	}
	switch expr := n.(type) {
	case *ast.IndexExpr:
		return isQuery(expr.X) && isToken(expr.Index)
	case *ast.CallExpr:
		method, ok := ast.Unparen(expr.Fun).(*ast.SelectorExpr)
		if !ok || len(expr.Args) != 1 || !isToken(expr.Args[0]) {
			return false
		}
		return method.Sel.Name == "FormValue" || method.Sel.Name == "Get" && isQuery(method.X)
	}
	return false
}

func rawServerError(n ast.Node) bool {
	literal, ok := n.(*ast.CompositeLit)
	if !ok {
		return false
	}
	typ := name(literal.Type)
	if typ != "BaseResp" && typ != "BaseRespWithId" && !(strings.Contains(typ, "Task") && strings.HasSuffix(typ, "Resp")) {
		return false
	}
	var serverError bool
	var msg ast.Expr
	for _, field := range literal.Elts {
		if kv, ok := field.(*ast.KeyValueExpr); ok {
			switch name(kv.Key) {
			case "Code":
				code := name(kv.Value)
				number, _ := strconv.ParseInt(code, 0, 32)
				serverError = number >= 500 && number < 600 || code == "ServerError" ||
					code == "StatusInternalServerError" || code == "StatusServiceUnavailable" ||
					code == "StatusBadGateway" || code == "StatusGatewayTimeout"
			case "Msg":
				msg = kv.Value
			}
		}
	}
	if serverError && msg != nil {
		for child := range ast.Preorder(msg) {
			if call, ok := child.(*ast.CallExpr); ok {
				switch name(call.Fun) {
				case "Error":
					return true
				case "Sprintf", "Sprint", "Sprintln":
					for _, arg := range call.Args {
						if v := name(arg); v == "err" || strings.HasSuffix(v, "Err") {
							return true
						}
					}
				}
			}
		}
	}
	return false
}

// Launching a goroutine says nothing about whether it did work. A reply
// immediately after the launch has not observed a result from that goroutine.
var claimsExecution = regexp.MustCompile(`已(经)?(开始|启动|完成)|执行成功|同步成功|(?i:\b(job|task|sync|has|was) (started|completed|finished)\b)`)

func unconfirmedExecution(n ast.Node) bool {
	block, ok := n.(*ast.BlockStmt)
	if !ok {
		return false
	}
	for i, stmt := range block.List {
		if _, ok := stmt.(*ast.GoStmt); !ok || i+1 == len(block.List) {
			continue
		}
		reply, ok := block.List[i+1].(*ast.ExprStmt)
		if !ok {
			continue
		}
		call, ok := reply.X.(*ast.CallExpr)
		if !ok || name(call.Fun) != "OkJson" {
			continue
		}
		for child := range ast.Preorder(call) {
			field, ok := child.(*ast.KeyValueExpr)
			if ok && name(field.Key) == "Msg" {
				msg, err := strconv.Unquote(name(field.Value))
				if err == nil && claimsExecution.MatchString(msg) {
					return true
				}
			}
		}
	}
	return false
}

func TestAPIPrivacy(t *testing.T) {
	for _, rule := range []struct {
		id, hint string
		reject   func(ast.Node) bool
	}{
		{"key-comparison", "use constant-time verification for worker keys", keyComparison},
		{"key-in-log", "remove the worker key from log arguments", keyInLog},
		{"token-in-url", "read bearer credentials from the Authorization header", tokenFromURL},
		{"raw-server-error", "return a public message instead of a raw error", rawServerError},
		{"async-receipt", "acknowledge receipt without claiming execution", unconfirmedExecution},
	} {
		t.Run(rule.id, func(t *testing.T) {
			files := token.NewFileSet()
			err := filepath.WalkDir("../../api", func(path string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
					return err
				}
				f, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
				if err != nil {
					return err
				}
				for n := range ast.Preorder(f) {
					if rule.reject(n) {
						t.Errorf("%s: %s", files.Position(n.Pos()), rule.hint)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestAsyncReceiptRule(t *testing.T) {
	for _, tc := range []struct {
		code string
		bad  bool
	}{
		{`go run(); httpx.OkJson(w, &types.BaseResp{Code: 0, Msg: "同步已开始"})`, true},
		{`go run(); httpx.OkJson(w, &types.BaseResp{Msg: "Job completed"})`, true},
		{`go run(); httpx.OkJson(w, &types.BaseResp{Msg: "已收到请求"})`, false},
		{`go run(); httpx.OkJson(w, &types.BaseResp{Msg: "Job has not started"})`, false},
		{`run(); httpx.OkJson(w, &types.BaseResp{Msg: "已完成"})`, false},
	} {
		expr, err := parser.ParseExpr("func() {" + tc.code + "}")
		if err != nil {
			t.Fatal(err)
		}
		if unconfirmedExecution(expr.(*ast.FuncLit).Body) != tc.bad {
			t.Errorf("unexpected receipt classification for %s", tc.code)
		}
	}
}

func TestPrivacyRules(t *testing.T) {
	for _, tc := range []struct {
		check      func(ast.Node) bool
		bad, valid string
	}{
		{keyComparison, "installKey != storedKey", `installKey == ""`},
		{tokenFromURL, `r.URL.Query().Get("token")`, `r.URL.Query().Get("page")`},
		{tokenFromURL, `r.URL.Query()["access_token"]`, `r.Header.Get("Authorization")`},
		{tokenFromURL, `r.FormValue("TOKEN")`, `r.PostFormValue("token")`},
		{rawServerError, `BaseRespWithId{Code: xerr.ServerError, Msg: err.Error()}`, `BaseRespWithId{Code: 500, Msg: "retry"}`},
		{rawServerError, `types.TaskQuickCreateResp{Code: 501, Msg: fmt.Sprintf("failed: %v", err)}`, `types.TaskQuickCreateResp{Code: 501, Msg: "unconfirmed"}`},
		{rawServerError, `types.BaseResp{Code: 503, Msg: storeErr.Error()}`, `types.BaseResp{Code: 409, Msg: "conflict"}`},
		{keyComparison, "secret == s.WorkerDefaultKey", "subtle.ConstantTimeCompare(a, b) == 1"},
		{keyInLog, `logx.Errorf("failed: %s", installKey)`, `logx.Errorf("failed: %s", r.RemoteAddr)`},
		{keyInLog, "log.Println(fmt.Sprint(req.InstallKey))", "log.Println(req.ID)"},
		{keyInLog, `logger.Infow("failed", logx.Field("key", providedKey))`, `logger.Errorw("failed", logx.Field("id", req.ID))`},
		{rawServerError, `types.BaseResp{Msg: "failed: " + cause.Error(), Code: 500}`, `types.BaseResp{Code: 500, Msg: "failed"}`},
		{rawServerError, `BaseResp{Code: http.StatusInternalServerError, Msg: fmt.Sprint(dbErr)}`, `BaseResp{Code: 500, Msg: fmt.Sprintf("saved %d", count)}`},
	} {
		for src, want := range map[string]bool{tc.bad: true, tc.valid: false} {
			expr, err := parser.ParseExpr(src)
			if err != nil {
				t.Fatal(err)
			}
			if tc.check(expr) != want {
				t.Errorf("reject %s = %v, want %v", src, !want, want)
			}
		}
	}
}
