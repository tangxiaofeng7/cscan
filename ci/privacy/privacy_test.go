// Package privacy lints production API files, including platform-specific files
// excluded by the build on the CI host. It never executes the inspected code.
package privacy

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
	switch n := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return n.Name
	case *ast.SelectorExpr:
		return n.Sel.Name
	}
	return ""
}

// Follow one local declaration. Later reassignments and interprocedural
// data flow are outside the scope of these syntax checks.
func initializer(expr ast.Expr) ast.Expr {
	id, ok := ast.Unparen(expr).(*ast.Ident)
	if ok && id.Obj != nil {
		var values []ast.Expr
		switch d := id.Obj.Decl.(type) {
		case *ast.AssignStmt:
			// go/parser represents a range variable's declaration as an
			// assignment. Its value comes from the iterable, not its index.
			if rhs, ok := d.Rhs[0].(*ast.UnaryExpr); ok && rhs.Op == token.RANGE {
				if len(d.Lhs) == 2 && name(d.Lhs[1]) == id.Name {
					return rhs.X
				}
				return nil
			}
			if first, ok := d.Lhs[0].(*ast.Ident); !ok || first.Obj != id.Obj {
				return nil
			}
			values = d.Rhs
		case *ast.ValueSpec:
			values = d.Values
		}
		if len(values) == 1 {
			return ast.Unparen(values[0])
		}
	}
	return nil
}

func workerKey(expr ast.Expr) bool {
	switch strings.ToLower(strings.ReplaceAll(name(expr), "_", "")) {
	case "installkey", "workerdefaultkey", "generateinstallkey":
		return true
	case "providedkey":
		// The validation service receives the key as an argument. Other
		// code uses workerKey and storedKey as ordinary Redis identifiers.
		if id, ok := ast.Unparen(expr).(*ast.Ident); ok && id.Obj != nil {
			if _, ok := id.Obj.Decl.(*ast.Field); ok {
				return true
			}
		}
	}
	if source := initializer(expr); source != nil {
		expr = source
	}
	switch source := ast.Unparen(expr).(type) {
	case *ast.CallExpr:
		switch name(source.Fun) {
		case "generateInstallKey":
			return true
		case "Get", "Getenv", "Result":
		default:
			return false
		}
		for node := range ast.Preorder(source) {
			if lit, ok := node.(*ast.BasicLit); ok {
				key, _ := strconv.Unquote(lit.Value)
				if strings.EqualFold(key, "X-Worker-Key") || key == "CSCAN_WORKER_KEY" || key == "cscan:worker:install_key" {
					return true
				}
			}
		}
	case *ast.SelectorExpr:
		return workerKey(source.Sel)
	}
	return false
}

// Search fields in request and query structs have literal semantics. Inspect
// concatenations and simple local aliases, stopping at escaping functions.
func unescapedSearch(expr ast.Expr, stack []ast.Node) bool {
	// A search term may be normalized, then quoted just before building the
	// filter. Only consider preceding assignments in the enclosing block.
	if id, ok := ast.Unparen(expr).(*ast.Ident); ok && id.Obj != nil {
		if source := initializer(expr); source != nil {
			expr = source
		}
		for i := len(stack) - 1; i >= 0; i-- {
			block, ok := stack[i].(*ast.BlockStmt)
			if !ok {
				continue
			}
			for _, stmt := range block.List {
				if stmt.End() >= id.Pos() {
					break
				}
				if assign, ok := stmt.(*ast.AssignStmt); ok && len(assign.Lhs) == 1 && len(assign.Rhs) == 1 {
					if dest, ok := assign.Lhs[0].(*ast.Ident); ok && dest.Obj == id.Obj {
						expr = assign.Rhs[0]
					}
				}
			}
			break
		}
	}
	raw := false
	ast.Inspect(expr, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CallExpr:
			return name(node.Fun) != "QuoteMeta" && name(node.Fun) != "regexpEscape"
		case *ast.SelectorExpr:
			id, ok := node.X.(*ast.Ident)
			if !ok || id.Obj == nil {
				break
			}
			field, ok := id.Obj.Decl.(*ast.Field)
			if !ok {
				break
			}
			typ := field.Type
			if ptr, ok := typ.(*ast.StarExpr); ok {
				typ = ptr.X
			}
			for _, suffix := range []string{"Req", "Request", "Query"} {
				if strings.HasSuffix(name(typ), suffix) {
					raw = true
				}
			}
		}
		return !raw
	})
	return raw
}

func empty(expr ast.Expr) bool {
	if lit, ok := ast.Unparen(expr).(*ast.BasicLit); ok {
		value, err := strconv.Unquote(lit.Value)
		return err == nil && value == ""
	}
	return name(expr) == "nil"
}

var logMethod = regexp.MustCompile(`^(Info|Warn|Debug|Error|Fatal|Panic|Print|Fprint|Log|Slow|Stat)(f|w|v|ln)?$`)

// Distinguish log sinks from ordinary API methods such as os.Stat,
// response.Error and fmt.Errorf, which have overlapping names.
func isLog(call *ast.CallExpr, packages map[string]bool) bool {
	fn := ast.Unparen(call.Fun)
	sel, ok := fn.(*ast.SelectorExpr)
	if !ok {
		return name(fn) == "print" || name(fn) == "println"
	}
	if !logMethod.MatchString(sel.Sel.Name) {
		return false
	}
	receiver := sel.X
	if chain, ok := receiver.(*ast.CallExpr); ok {
		if method, ok := chain.Fun.(*ast.SelectorExpr); ok {
			receiver = method.X
		}
	}
	switch strings.ToLower(name(receiver)) {
	case "fmt":
		return strings.HasPrefix(sel.Sel.Name, "Print") ||
			strings.HasPrefix(sel.Sel.Name, "Fprint") && len(call.Args) > 0 &&
				(selector(call.Args[0], "os", "Stdout") || selector(call.Args[0], "os", "Stderr"))
	case "logger", "log":
		return true
	}
	if id, ok := receiver.(*ast.Ident); ok && id.Obj != nil {
		if field, ok := id.Obj.Decl.(*ast.Field); ok {
			if ptr, ok := field.Type.(*ast.StarExpr); ok {
				return strings.HasSuffix(name(ptr.X), "Logic")
			}
		}
		return false // a local has shadowed the package alias
	}
	return packages[name(receiver)]
}

func logsCredential(call *ast.CallExpr) bool {
	for _, arg := range call.Args {
		found := false
		ast.Inspect(arg, func(n ast.Node) bool {
			switch e := n.(type) {
			case *ast.CallExpr:
				if name(e.Fun) == "len" || selector(e.Fun, "subtle", "ConstantTimeCompare") {
					return false
				}
				found = found || workerKey(e)
			case *ast.BinaryExpr:
				return e.Op == token.ADD
			case *ast.Ident:
				switch strings.ToLower(e.Name) {
				case "password", "redispassword", "accesssecret", "apikey", "accesstoken", "refreshtoken", "tokenstr":
					found = true
				default:
					found = found || workerKey(e)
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

// The first result of wsutil.ReadClientData is untrusted frame content.
// Keep diagnostics such as len(frame) and the error type available.
func logsFrame(call *ast.CallExpr) bool {
	found := false
	for _, arg := range call.Args {
		ast.Inspect(arg, func(n ast.Node) bool {
			if nested, ok := n.(*ast.CallExpr); ok && name(nested.Fun) == "len" {
				return false
			}
			id, ok := n.(*ast.Ident)
			if !ok || id.Obj == nil {
				return true
			}
			if decl, ok := id.Obj.Decl.(*ast.ValueSpec); ok && decl.Names[0].Obj != id.Obj {
				return false
			}
			if read, ok := initializer(id).(*ast.CallExpr); ok {
				switch name(read.Fun) {
				case "ReadClientData", "ReadServerData":
					found = true
				}
			}
			return !found
		})
	}
	return found
}

func imports(file *ast.File) (string, map[string]bool) {
	var jwt string
	loggers := make(map[string]bool)
	for _, imp := range file.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		alias := filepath.Base(path)
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		switch path {
		case "log", "log/slog", "github.com/zeromicro/go-zero/core/logx":
			loggers[alias] = true
		}
		if strings.HasPrefix(path, "github.com/golang-jwt/jwt/") {
			jwt = alias
			if imp.Name == nil {
				jwt = "jwt"
			}
		}
	}
	return jwt, loggers
}

// The API signs with HMAC. Recognize the existing early rejection in the
// key callback and the library's explicit allow-list option.
func guardedJWT(call *ast.CallExpr, pkg string, keyIndex int) bool {
	if len(call.Args) <= keyIndex {
		return false
	}
	explicit := false
	for _, arg := range call.Args[keyIndex+1:] {
		option, ok := ast.Unparen(arg).(*ast.CallExpr)
		if !ok || len(option.Args) != 1 || !selector(option.Fun, pkg, "WithValidMethods") {
			continue
		}
		list, ok := option.Args[0].(*ast.CompositeLit)
		if !ok || len(list.Elts) == 0 {
			return false
		}
		for _, elem := range list.Elts {
			// The JWT package also exposes the approved algorithm names via Alg().
			if alg, ok := ast.Unparen(elem).(*ast.CallExpr); ok && len(alg.Args) == 0 {
				if sel, ok := alg.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Alg" &&
					(selector(sel.X, pkg, "SigningMethodHS256") || selector(sel.X, pkg, "SigningMethodHS384") || selector(sel.X, pkg, "SigningMethodHS512")) {
					continue
				}
			}
			lit, ok := elem.(*ast.BasicLit)
			if !ok {
				return false
			}
			method, _ := strconv.Unquote(lit.Value)
			if method != "HS256" && method != "HS384" && method != "HS512" {
				return false
			}
		}
		explicit = true
	}
	if explicit || keyIndex < 0 {
		return explicit
	}
	key, ok := ast.Unparen(call.Args[keyIndex]).(*ast.FuncLit)
	if !ok || len(key.Body.List) == 0 || len(key.Type.Params.List) != 1 || len(key.Type.Params.List[0].Names) != 1 {
		return false
	}
	guard, ok := key.Body.List[0].(*ast.IfStmt)
	if !ok || len(guard.Body.List) == 0 {
		return false
	}
	check, ok := guard.Init.(*ast.AssignStmt)
	if !ok || len(check.Lhs) != 2 || len(check.Rhs) != 1 {
		return false
	}
	assertion, ok := check.Rhs[0].(*ast.TypeAssertExpr)
	if !ok || !selector(assertion.X, key.Type.Params.List[0].Names[0].Name, "Method") {
		return false
	}
	method, ok := assertion.Type.(*ast.StarExpr)
	if !ok || !selector(method.X, pkg, "SigningMethodHMAC") {
		return false
	}
	negation, ok := ast.Unparen(guard.Cond).(*ast.UnaryExpr)
	if !ok || negation.Op != token.NOT || name(negation.X) != name(check.Lhs[1]) {
		return false
	}
	reject, ok := guard.Body.List[0].(*ast.ReturnStmt)
	return ok && len(reject.Results) == 2 && name(reject.Results[0]) == "nil" && name(reject.Results[1]) != "nil"
}

func selector(expr ast.Expr, pkg, method string) bool {
	sel, ok := ast.Unparen(expr).(*ast.SelectorExpr)
	return ok && name(sel.X) == pkg && sel.Sel.Name == method
}

func lint(file *ast.File, report func(token.Pos, string)) {
	jwt, loggers := imports(file)
	if jwt == "." {
		report(file.Pos(), "jwt-method: use a named JWT import so parser calls are checked")
	}
	ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
		switch n := node.(type) {
		case *ast.KeyValueExpr:
			if lit, ok := n.Key.(*ast.BasicLit); ok {
				if key, _ := strconv.Unquote(lit.Value); key == "$regex" && unescapedSearch(n.Value, stack) {
					report(n.Pos(), "regex-input: quote request fields with regexp.QuoteMeta")
				}
			}
		case *ast.BinaryExpr:
			if (n.Op == token.EQL || n.Op == token.NEQ) &&
				(workerKey(n.X) && !empty(n.Y) || workerKey(n.Y) && !empty(n.X)) {
				report(n.Pos(), "key-comparison: use constant-time worker key verification")
			}
		case *ast.CallExpr:
			if isLog(n, loggers) {
				if logsCredential(n) {
					report(n.Pos(), "key-in-log: remove the credential from log arguments")
				}
				if logsFrame(n) {
					report(n.Pos(), "frame-in-log: log the byte count instead of WebSocket contents")
				}
			}
			sel, ok := ast.Unparen(n.Fun).(*ast.SelectorExpr)
			if !ok || jwt == "" {
				break
			}
			id, ok := ast.Unparen(sel.X).(*ast.Ident)
			if !ok || id.Obj != nil || id.Name != jwt {
				break
			}
			if (sel.Sel.Name == "NewParser" && !guardedJWT(n, jwt, -1)) ||
				(sel.Sel.Name == "Parse" && !guardedJWT(n, jwt, 1)) ||
				(sel.Sel.Name == "ParseWithClaims" && !guardedJWT(n, jwt, 2)) {
				report(n.Pos(), "jwt-method: restrict JWT signing methods before returning a key")
			}
		}
		return true
	})
}

func TestAPIPrivacy(t *testing.T) {
	files := token.NewFileSet()
	count := 0
	err := filepath.WalkDir("../../api", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			return err
		}
		count++
		lint(f, func(pos token.Pos, hint string) {
			t.Errorf("%s: %s", files.Position(pos), hint)
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("no production API sources found")
	}
}

func TestPrivacyRules(t *testing.T) {
	for _, rule := range []struct {
		name          string
		reject, allow []string
	}{
		{
			name: "key-comparison",
			reject: []string{
				`installKey != storedKey`,
				`supplied := r.Header.Get("X-Worker-Key"); supplied != expected`,
				`expected, err := redis.Get(ctx, "cscan:worker:install_key").Result(); expected == supplied`,
				`if r.Header.Get("X-Worker-Key") == supplied { return }`,
				`secret == (s.WorkerDefaultKey)`,
				`key := cfg.WorkerDefaultKey; key != received`,
			},
			allow: []string{
				`workerKey := "cscan:worker:" + id; if workerKey != storedKey { return }`,
				`req.InstallKey == ""`,
				`nil != providedKey`,
				`subtle.ConstantTimeCompare([]byte(providedKey), []byte(storedKey)) != 1`,
			},
		},
		{
			name: "key-in-log",
			reject: []string{
				`logx.Errorf("invalid install key: %s", installKey)`,
				`audit.Warn("invalid key", "key", providedKey)`,
				`audit.With("id", id).Info("secret", filter.Password)`,
				`fmt.Fprintln(os.Stderr, req.InstallKey)`,
				`logx.WithContext(ctx).Infof("%s", r.Header.Get("X-Worker-Key"))`,
				`logger.Infow("attempt", logx.Field("key", req.InstallKey))`,
				`log.Println(fmt.Sprint(s.WorkerDefaultKey))`,
				`renewed := generateInstallKey(); l.Logger.Infof("key %s", renewed)`,
				`var alias = req.InstallKey; log.Print(alias)`,
			},
			allow: []string{
				`fmt.Fprintf(buf, "%s", req.InstallKey)`,
				`var err = fmt.Errorf("code %v", req.Password)`,
				`other.Info(req.InstallKey); os.Stat(req.Password)`,
				`audit := other; audit.Info(req.InstallKey)`,
				`workerKey := "cscan:worker:" + id; logx.Info(workerKey)`,
				`logx.Info("configured", req.Password != "", len(req.InstallKey))`,
				`key, err := redis.Get(ctx, "cscan:worker:install_key").Result(); logx.Error(err)`,
				`logx.Info("X-Worker-Key")`,
				`logx.Errorf("invalid install key from %s", r.RemoteAddr)`,
				`newKey := cache.Index(); log.Printf("%s", newKey)`,
			},
		},
		{
			name: "frame-in-log",
			reject: []string{
				`data, _, err := wsutil.ReadClientData(conn); logx.Errorf("%v: %s", err, string(data))`,
				`var raw, op, err = wire.ReadServerData(conn); audit.Warn("wire", "raw", raw[:2])`,
			},
			allow: []string{
				`frame, _, err := wire.ReadClientData(conn); logx.Errorf("%T (%d bytes)", err, len(frame))`,
				`var raw, op, err = wire.ReadServerData(conn); audit.Warn("wire", "op", op, "bytes", len(raw))`,
				`raw, _, err := wire.ReadClientData(conn); json.Unmarshal(raw, &msg)`,
			},
		},
		{
			name: "jwt-method",
			reject: []string{
				`j.Parse(raw, func(t *j.Token) (any, error) { return key, nil })`,
				`j.Parse(raw, func(t *j.Token) (any, error) {
			if _, ok := t.Method.(*j.SigningMethodHMAC); ok { return nil, errMethod }
			return key, nil })`,
				`j.ParseWithClaims(raw, claims, key)`,
				`j.NewParser(j.WithValidMethods([]string{j.SigningMethodNone.Alg()}))`,
				`j.NewParser(j.WithValidMethods([]string{}))`,
				`j.NewParser(j.WithValidMethods([]string{"HS256", "none"}))`,
			},
			allow: []string{
				`j.Parse(raw, func(t *j.Token) (any, error) {
			if _, ok := t.Method.(*j.SigningMethodHMAC); !ok { return nil, errMethod }
			return key, nil })`,
				`j.ParseWithClaims(raw, claims, key, j.WithValidMethods([]string{"HS256"}))`,
				`j.ParseWithClaims(raw, claims, key, j.WithValidMethods([]string{j.SigningMethodHS256.Alg()}))`,
				`j.NewParser(j.WithValidMethods([]string{"HS256"}))`,
				`other.Parse(value)`,
				`j := other; j.Parse(value)`,
			},
		},
		{
			name: "regex-input",
			reject: []string{
				`f := bson.M{"$regex": filter.Name}`,
				`q := strings.TrimSpace(filter.Name); f := bson.M{"$regex": q}`,
				`q := filter.Name; if ok {q = regexp.QuoteMeta(q)}; f := bson.M{"$regex": q}`,
				`for _, q := range filter.Names { f := bson.M{"$regex": q} }`,
				`f := bson.M{"$regex": "^" + filter.Name + "$"}`,
			},
			allow: []string{
				`q := filter.Name; q = regexp.QuoteMeta(q); f := bson.M{"$regex": q}`,
				`for _, q := range filter.Names { f := bson.M{"$regex": regexp.QuoteMeta(q)} }`,
				`f := bson.M{"$regex": "^" + regexp.QuoteMeta(filter.Name) + "$"}`,
				`escaped := regexp.QuoteMeta(filter.Name); f := bson.M{"$regex": escaped}`,
				`f := bson.M{"name": filter.Name}`,
			},
		},
	} {
		t.Run(rule.name, func(t *testing.T) {
			if len(rule.reject) == 0 || len(rule.allow) == 0 {
				t.Fatal("each rule needs both valid and invalid examples")
			}
			for _, code := range rule.reject {
				checkExample(t, code, rule.name)
			}
			for _, code := range rule.allow {
				checkExample(t, code, "")
			}
		})
	}
}

func checkExample(t *testing.T, code, want string) {
	t.Helper()
	src := `package p
import j "github.com/golang-jwt/jwt/v4"
import "github.com/zeromicro/go-zero/core/logx"
import audit "log/slog"
func example(filter *types.ListReq, providedKey string) {` + code + "}"
	file, err := parser.ParseFile(token.NewFileSet(), "example.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	lint(file, func(_ token.Pos, hint string) {
		rule, _, _ := strings.Cut(hint, ":")
		got = append(got, rule)
	})
	if strings.Join(got, ",") != want {
		t.Errorf("%s: got %v, want %q", code, got, want)
	}
}
