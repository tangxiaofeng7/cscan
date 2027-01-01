package container

import (
	"encoding/json"
	"io"
	"net/http"
)

// parseBody 解析 JSON 请求体
func parseBody(r *http.Request, v interface{}) error {
	// net/http owns the incoming body and closes it when the handler returns.
	const maxBody = 64 << 10
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return err
	}
	if len(body) > maxBody {
		return &http.MaxBytesError{Limit: maxBody}
	}
	if len(body) == 0 {
		return nil
	}
	return json.Unmarshal(body, v)
}
