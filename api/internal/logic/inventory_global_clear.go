package logic

import (
	"encoding/json"
	"mime"
	"net/http"

	"cscan/api/internal/svc"
	"cscan/internal/jsonform"

	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
)

type globalClearRequest struct {
	PreviewID     string `json:"previewId"`
	Scope         string `json:"scope"`
	Preview       bool   `json:"preview"`
	Confirm       bool   `json:"confirm"`
	ExpectedCount *int64 `json:"expectedCount"`
}

// 清空操作必须从独立全局入口预览并确认。拒绝旧的空请求及夹带筛选条件的请求。
func parseGlobalClear(r *http.Request) (globalClearRequest, bool) {
	var req globalClearRequest
	if r.URL.RawQuery != "" {
		return req, false
	}
	if contentType := r.Header.Get("Content-Type"); contentType != "" {
		if media, _, err := mime.ParseMediaType(contentType); err != nil || media != "application/json" {
			return req, false
		}
	}
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 4096))
	decoder.UseNumber()
	fields, ok := jsonform.Object(decoder)
	if !ok {
		return req, false
	}
	for key, value := range fields {
		if value == nil {
			return req, false
		}
		switch key {
		case "scope", "preview", "confirm", "previewId", "expectedCount":
		default:
			return req, false
		}
	}
	body, err := json.Marshal(fields)
	if err != nil || json.Unmarshal(body, &req) != nil || req.Scope != "global" || req.Preview == req.Confirm {
		return req, false
	}
	if req.Preview {
		return req, req.ExpectedCount == nil && fields["previewId"] == nil
	}
	return req, req.ExpectedCount != nil && *req.ExpectedCount > 0 && len(req.PreviewID) == 64
}

func GlobalClearHandler(s *svc.ServiceContext, collection string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		send := func(code int, msg string, n int64) {
			httpx.OkJson(w, map[string]any{"code": code, "msg": msg, "count": n, "deletedCount": n})
		}
		req, ok := parseGlobalClear(r)
		if !ok || (collection != "vul" && collection != "dirscan_result" && collection != "jsfinder") {
			send(400, "请在全局清理页面重新预览并确认", 0)
			return
		}
		coll := s.MongoDB.Collection(collection)
		ctx := r.Context()
		review := newInventoryReview("global")
		count, err := review.read(ctx, coll, bson.M{}, req.Confirm)
		if err != nil {
			send(500, "无法核对清理数量", 0)
			return
		}
		if req.Preview {
			httpx.OkJson(w, map[string]any{"code": 0, "count": count, "deletedCount": 0, "retainedEvents": review.retainedEvents, "previewId": review.previewID()})
			return
		}
		if count != *req.ExpectedCount || review.previewID() != req.PreviewID {
			send(409, "清理范围已改变，请重新预览", 0)
			return
		}
		deleted, err := review.remove(ctx, coll, bson.M{})
		if s.QueryCache != nil {
			s.QueryCache.Clear()
		}
		if err != nil || deleted != count {
			send(409, "清理未全部确认，请刷新列表后重新核对", deleted)
			return
		}
		send(0, "清理完成", deleted)
	}
}
