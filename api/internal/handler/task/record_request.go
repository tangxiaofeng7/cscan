package task

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"cscan/api/internal/types"

	"github.com/zeromicro/go-zero/core/mapping"
)

// 错写在其他字段或 URL 中的编辑标识不能当作省略。只接受对应接口的确切字段名。
func recordIdentityKey(key string) string {
	key = strings.ToLower(strings.TrimSpace(key))
	switch strings.ReplaceAll(strings.ReplaceAll(key, "_", ""), "-", "") {
	case "id", "crontaskid", "taskid":
		return "id"
	case "tasktype":
		return "taskType"
	case "editrevision", "namerevision":
		return "editRevision"
	case "draftrevision":
		return "draftRevision"
	}
	return ""
}

func validRecordField(key string, value any, draft bool) bool {
	canonical := recordIdentityKey(key)
	if canonical == "" {
		return true
	}
	if canonical != key {
		return false
	}
	if key == "draftRevision" {
		number, ok := value.(json.Number)
		if !draft || !ok {
			return false
		}
		revision, err := number.Int64()
		return err == nil && revision >= 0
	}
	if draft && key != "id" {
		return false
	}
	v, ok := value.(string)
	return ok && v == strings.TrimSpace(v) && (v != "" || (!draft && key != "editRevision"))
}

// 沿用 go-zero 的 JSON 映射规则与正文大小上限。在映射前拒绝歧义的身份字段和重复键。
func readRecordRequest[T types.MainTaskUpdateReq | CronTaskSaveReq | spacePlanPatch](w http.ResponseWriter, r *http.Request, req *T) bool {
	_, draft := any(req).(*types.MainTaskUpdateReq)
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return false
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return false
	}
	for key := range query {
		if recordIdentityKey(key) != "" {
			return false
		}
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20))
	decoder.UseNumber()
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	fields := make(map[string]any)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if _, duplicate := fields[key]; err != nil || !ok || duplicate {
			return false
		}
		var value any
		if err := decoder.Decode(&value); err != nil || !validRecordField(key, value, draft) {
			return false
		}
		fields[key] = value
	}
	if _, space := any(req).(*spacePlanPatch); space {
		// 空间计划补丁只接受已知字符串字段，禁止隐藏字段、嵌套对象和空白值。
		for key, value := range fields {
			switch key {
			case "id", "editRevision", "name", "query", "platform", "scheduleType", "scheduleTime", "cronSpec":
				if v, ok := value.(string); !ok || strings.TrimSpace(v) == "" {
					return false
				}
			default:
				return false
			}
		}
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return false
	}
	_, err = decoder.Token()
	return err == io.EOF && mapping.UnmarshalJsonMap(fields, req) == nil
}
