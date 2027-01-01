package asset

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type registrationPage struct {
	ID       string `json:"id"`
	Page     int    `json:"page"`
	PageSize int    `json:"pageSize"`
}

// Keep account identifiers and unrelated private metadata out of the response.
type registrationEvent struct {
	ActorName string                       `bson:"actor_name" json:"actorName"`
	Reason    string                       `bson:"reason" json:"reason"`
	Revision  int64                        `bson:"revision" json:"revision"`
	At        time.Time                    `bson:"at" json:"at"`
	Before    *model.InventoryRegistration `bson:"before" json:"before"`
	After     model.InventoryRegistration  `bson:"after" json:"after"`
}

type registrationHistory struct {
	Code  int                 `json:"code"`
	Total int                 `bson:"total" json:"total"`
	List  []registrationEvent `bson:"list" json:"list"`
}

// RegistrationHistoryHandler is restricted to interactive inventory administrators.
func RegistrationHistoryHandler(s *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var req registrationPage
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		if err != nil || json.Unmarshal(body, &req) != nil || req.Page < 1 || req.Page > 1000000 || req.PageSize < 1 || req.PageSize > 50 {
			response.ErrorWithCode(w, 400, "登记历史分页参数无效")
			return
		}
		if _, _, err := model.DecodeTargetID(req.ID); err != nil || strings.TrimSpace(req.ID) != req.ID || len(req.ID) > 512 {
			response.ErrorWithCode(w, 400, "登记记录编号无效")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		// SaveRegistration appends each revision in the same document. Read both
		// count and the requested page from one revision, newest first.
		history := bson.M{"$ifNull": bson.A{"$registration_history", bson.A{}}}
		projection := bson.M{
			"_id":   0,
			"total": bson.M{"$size": history},
			"list":  bson.M{"$slice": bson.A{bson.M{"$reverseArray": history}, (req.Page - 1) * req.PageSize, req.PageSize}},
		}
		var result registrationHistory
		err = s.MongoDB.Collection("asset_target_meta").FindOne(ctx, bson.M{"_id": req.ID}, options.FindOne().SetProjection(projection)).Decode(&result)
		if errors.Is(err, mongo.ErrNoDocuments) {
			response.ErrorWithCode(w, 404, "登记记录不存在")
			return
		}
		if err != nil || result.List == nil {
			response.ErrorWithCode(w, 503, "暂时无法读取登记历史")
			return
		}
		httpx.OkJson(w, result)
	}
}
