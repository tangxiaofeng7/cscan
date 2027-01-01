package task

import (
	"net/http"
	"testing"
)

func TestTaskArchiveRequestBoundary(t *testing.T) {
	const (
		single = `"id":"000000000000000000000001"`
		batch  = `"ids":["000000000000000000000001","000000000000000000000002"]`
	)
	for _, tc := range []struct {
		path    string
		handler http.HandlerFunc
		field   string
	}{
		{"archive", MainTaskArchiveHandler(nil), batch},
		{"restore", MainTaskRestoreHandler(nil), batch},
		{"batchDelete", MainTaskBatchDeleteHandler(nil), batch},
		{"delete", MainTaskDeleteHandler(nil), single},
	} {
		t.Run(tc.path, func(t *testing.T) {
			path := "/api/v1/task/" + tc.path
			valid := "{" + tc.field + "}"
			// Call just the handler without an actor. Valid forms reach the
			// actor check and stop there, before any access to stored records.
			checkRecordRejection(t, tc.handler, path, "", valid, 200, 401)
			for name, body := range map[string]string{
				"duplicate": "{" + tc.field + "," + tc.field + "}",
				"trailing":  valid + " {}",
				"unknown":   "{" + tc.field + `,"archive":false}`,
				"mixed":     "{" + single + "," + batch + "}",
				"missing":   `{}`,
				"string":    `{"ids":"[\"000000000000000000000001\"]"}`,
				"null item": `{"ids":["000000000000000000000001",null]}`,
				"wrong key": `{"IDS":["000000000000000000000001"]}`,
				"number":    `{"id":123456789012345678901234}`,
			} {
				t.Run(name, func(t *testing.T) {
					checkRecordRejection(t, tc.handler, path, "", body, 200, 400)
				})
			}
		})
	}
}
