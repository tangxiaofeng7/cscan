package handler

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"strconv"
	"testing"

	"cscan/api/internal/middleware"

	"github.com/stretchr/testify/require"
)

// RegisterHandlers starts a permanent Redis subscription. Inspect the route
// declarations without starting the service or invoking any write handler.
func TestCompatibilityRouteAliases(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "routes.go", nil, parser.SkipObjectResolution)
	require.NoError(t, err)
	type route struct{ group, method, handler string }
	routes := map[string][]route{}
	ast.Inspect(file, func(node ast.Node) bool {
		stmt, ok := node.(*ast.AssignStmt)
		if !ok || len(stmt.Rhs) != 1 || len(stmt.Lhs) != 1 {
			return true
		}
		group, ok := stmt.Rhs[0].(*ast.CompositeLit)
		if !ok || types.ExprString(group.Type) != "[]rest.Route" {
			return true
		}
		for _, elem := range group.Elts {
			entry, ok := elem.(*ast.CompositeLit)
			if !ok {
				continue
			}
			fields := map[string]string{}
			for _, item := range entry.Elts {
				if pair, ok := item.(*ast.KeyValueExpr); ok {
					fields[types.ExprString(pair.Key)] = types.ExprString(pair.Value)
				}
			}
			path, err := strconv.Unquote(fields["Path"])
			if err == nil {
				routes[path] = append(routes[path], route{types.ExprString(stmt.Lhs[0]), fields["Method"], fields["Handler"]})
			}
		}
		return false
	})
	for alias, canonical := range map[string]string{
		"/api/v1/organization/create": "/api/v1/organization/save",
		"/api/v1/blacklist/save":      "/api/v1/blacklist/config/save",
		"/api/v1/task/cron/create":    "/api/v1/task/cron/save",
		"/api/v1/poc/detail":          "/api/v1/poc/nuclei/detail",
	} {
		t.Run(alias, func(t *testing.T) {
			require.Len(t, routes[canonical], 1, canonical)
			require.Len(t, routes[alias], 1, alias)
			require.Equal(t, "http.MethodPost", routes[canonical][0].method)
			require.NotEmpty(t, routes[canonical][0].handler)
			require.Equal(t, routes[canonical], routes[alias], "alias must use the same handler and authorization group")
			require.Equal(t, middleware.RouteToScope(canonical), middleware.RouteToScope(alias))
		})
	}
}
