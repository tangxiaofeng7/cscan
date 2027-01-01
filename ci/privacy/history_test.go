//go:build regressionhistory

package privacy

import (
	"go/ast"
	"go/token"
	"strings"
	"testing"

	"cscan/ci/historytest"
)

func TestHistoricalPrivacy(t *testing.T) {
	for _, tc := range []struct{ commit, path, rule string }{
		{"a77a848", "api/internal/middleware/workerauth.go", "key-comparison"},
		{"07253ec", "api/internal/handler/worker/wshandler.go", "key-in-log"},
		{"864256f", "api/internal/middleware/authmiddleware.go", "jwt-method"},
		{"a347e28", "api/internal/logic/assetinventorylogic.go", "regex-input"},
		{"0e79ee9", "api/internal/logic/assetlogic.go", "regex-input"},
		{"40fcb6b", "api/internal/logic/workerinstalllogic.go", "key-comparison"},
	} {
		t.Run(tc.commit, func(t *testing.T) {
			historytest.Check(t, tc.commit, tc.path, func(file *ast.File) bool {
				found := false
				lint(file, func(_ token.Pos, message string) {
					found = found || strings.HasPrefix(message, tc.rule+":")
				})
				return found
			})
		})
	}
}
