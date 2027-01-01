package response

import (
	"fmt"
	"net/http/httptest"
	"testing"

	"cscan/pkg/xerr"
)

func TestWrappedBusinessError(t *testing.T) {
	w := httptest.NewRecorder()
	cause := xerr.NewCodeErrorMsg(xerr.UserNotFound, "account unavailable")
	Error(w, fmt.Errorf("private diagnostic: %w", cause))
	if got := readResponse(t, w); got.Code != cause.Code || got.Msg != cause.Msg || got.Data != nil {
		t.Errorf("wrapped business error lost its public code or message: %+v", got)
	}
}
