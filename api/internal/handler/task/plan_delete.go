package task

import (
	"fmt"
	"net/http"
	"strings"
	"unicode"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

type planDeleteReceipt struct {
	Requested int `json:"requested"`
	Deleted   int `json:"deleted"`
	Missing   int `json:"missing"`
	Failed    int `json:"failed"`
}

func planDeleteHandler(s *svc.ServiceContext, batch bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ids, ok := middleware.ReadCronDelete(w, r, batch)
		if !ok {
			response.ParamError(w, "请核对待删除的计划编号")
			return
		}
		deletePlanRecords(w, r, s, ids)
	}
}

func deletePlanRecords(w http.ResponseWriter, r *http.Request, s *svc.ServiceContext, ids []string) {
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" || id != strings.TrimSpace(id) || strings.IndexFunc(id, unicode.IsControl) >= 0 || seen[id] {
			response.ParamError(w, "计划编号无效或重复")
			return
		}
		seen[id] = true
	}
	ctx := r.Context()
	access := middleware.CurrentCronAccess(ctx)
	if !access.Scan && !access.Space {
		response.StatusError(w, http.StatusForbidden, "无权删除计划")
		return
	}
	records, err := s.CronTaskModel.FindForDeletion(ctx, ids)
	if err != nil {
		response.ErrorWithCode(w, http.StatusInternalServerError, "无法核对待删除的计划")
		return
	}
	// 先授权整个选择。不能先删除有权访问的行，再发现同批包含另一菜单的记录。
	for _, record := range records {
		if !access.Allows(record.TaskType) {
			response.StatusError(w, http.StatusForbidden, "无权删除所选计划")
			return
		}
	}
	counts := planDeleteReceipt{Requested: len(ids)}
	for _, id := range ids {
		record, found := records[id]
		if !found {
			counts.Missing++
			continue
		}
		deleted, err := s.CronTaskModel.DeleteRecordIfCurrent(ctx, record)
		if err != nil || !deleted {
			counts.Failed++
			continue
		}
		counts.Deleted++
		if s.RedisClient != nil {
			removeCronTaskFromRedis(ctx, s, id)
			s.RedisClient.Publish(ctx, "cscan:cron:remove", id)
		}
	}
	code := 0
	if counts.Deleted != counts.Requested {
		code = http.StatusConflict
	}
	msg := fmt.Sprintf("请求删除 %d 条，已删除 %d 条，原已不存在 %d 条，未确认 %d 条",
		counts.Requested, counts.Deleted, counts.Missing, counts.Failed)
	httpx.OkJson(w, map[string]any{"code": code, "msg": msg, "data": counts})
}
