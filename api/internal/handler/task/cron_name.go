package task

import (
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/zeromicro/go-zero/rest/httpx"
)

type cronNameRequest struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	NameRevision string `json:"nameRevision"`
}

// 仅改名不能经过整份保存接口，也不应触发配置重建、缓存重载或模板计数。
func CronTaskRenameHandler(s *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if failure := checkRecordEditAccess(ctx, s, "/cron-task/edit/:id"); failure != nil {
			httpx.WriteJson(w, failure.Code, failure)
			return
		}
		req, valid := readCronNameRequest(r.Body)
		if !valid {
			httpx.OkJson(w, types.BaseResp{Code: 400, Msg: "请核对计划编号、名称和版本"})
			return
		}
		if s.CronTaskModel == nil {
			httpx.OkJson(w, types.BaseResp{Code: 500, Msg: "无法确认计划名称是否已保存"})
			return
		}
		ok, err := s.CronTaskModel.RenameRecord(ctx, req.ID, req.NameRevision, req.Name)
		if err != nil {
			httpx.OkJson(w, types.BaseResp{Code: 500, Msg: "无法确认计划名称是否已保存"})
			return
		}
		if !ok {
			httpx.OkJson(w, types.BaseResp{Code: 409, Msg: "计划记录已变更，请返回列表核对"})
			return
		}
		httpx.OkJson(w, types.BaseResp{Msg: "名称已更新"})
	}
}

// 只接受三个精确的字段名。普通结构体解码会忽略大小写，并用最后一个值覆盖重复键。
func readCronNameRequest(body io.Reader) (cronNameRequest, bool) {
	var req cronNameRequest
	decoder := json.NewDecoder(body)
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return req, false
	}
	remaining := map[string]*string{"id": &req.ID, "name": &req.Name, "nameRevision": &req.NameRevision}
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return req, false
		}
		field, ok := key.(string)
		dest := remaining[field]
		if !ok || dest == nil || decoder.Decode(dest) != nil {
			return req, false
		}
		delete(remaining, field)
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') || len(remaining) > 0 {
		return req, false
	}
	_, err := decoder.Token()
	return req, err == io.EOF && req.ID != "" && req.ID == strings.TrimSpace(req.ID) &&
		strings.TrimSpace(req.Name) != "" && validRecordRevision(req.NameRevision)
}

func validRecordRevision(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil && strings.ToLower(value) == value
}
