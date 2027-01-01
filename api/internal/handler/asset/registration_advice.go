package asset

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/pkg/response"
	"cscan/pkg/utils"

	"github.com/zeromicro/go-zero/rest/httpx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const adviceLimit = 100

type adviceRequest struct {
	Targets       string   `json:"targets"`
	AssetIDs      []string `json:"assetIds"`
	IncludeGroups bool     `json:"includeGroups,omitempty"`
}

type adviceGroup struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type registrationReminder struct {
	*model.InventoryRegistration
	Registered bool `json:"registered,omitempty"`
}

type groupReminder struct {
	Label        string               `json:"label"`
	Registration registrationReminder `json:"registration"`
}

type adviceResult struct {
	Code          int             `json:"code"`
	ServerTime    int64           `json:"serverTime"`
	Missing       int             `json:"missing"`
	Incomplete    bool            `json:"incomplete"`
	Registrations []groupReminder `json:"registrations"`
	Groups        []adviceGroup   `json:"groups,omitempty"`
}

// RegistrationAdviceHandler only looks up manually recorded group information.
// An entry is not a decision about any member of the group.
func RegistrationAdviceHandler(s *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var req adviceRequest
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) {
			response.ErrorWithCode(w, 413, "登记核对输入过大，请分批复核")
			return
		}
		if err != nil || json.Unmarshal(body, &req) != nil {
			response.ParamError(w, "登记核对参数无效")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		result, err := readRegistrationAdvice(ctx, s.MongoDB, req)
		if err != nil {
			response.ErrorWithCode(w, 500, "暂时无法核对登记，请稍后重试")
			return
		}
		if !middleware.CanReadInventoryRegistration(ctx) {
			for i := range result.Registrations {
				result.Registrations[i].Registration = registrationReminder{Registered: true}
			}
		}
		result.ServerTime = time.Now().UnixMilli()
		httpx.OkJson(w, result)
	}
}

func readRegistrationAdvice(ctx context.Context, db *mongo.Database, req adviceRequest) (adviceResult, error) {
	result := adviceResult{Registrations: []groupReminder{}}
	tokens := utils.SplitTargetTokens(req.Targets)
	total := len(tokens) + len(req.AssetIDs)
	result.Incomplete = total == 0 || total > adviceLimit
	groups := map[string]string{}
	for _, token := range tokens[:min(len(tokens), adviceLimit)] {
		kind, label, ok := utils.ParseScanTarget(token)
		// A manually registered domain name can contain hyphens. Resolve it
		// exactly as inventory records do, only for this metadata lookup.
		if !ok && strings.Contains(token, "-") && utils.IsValidDomain(token) {
			groupType, groupLabel := model.ResolveAssetTarget(token, "")
			kind, label, ok = string(groupType), groupLabel, groupLabel != ""
		}
		if !ok {
			result.Incomplete = true
			continue
		}
		groups[model.EncodeTargetID(model.AssetTargetType(kind), label)] = label
	}
	var ids []primitive.ObjectID
	for _, raw := range req.AssetIDs[:min(len(req.AssetIDs), max(0, adviceLimit-len(tokens)))] {
		raw = strings.TrimSpace(raw)
		// The schedule picker supplies target group IDs. Look them up exactly
		// as selected, including those with no individual inventory rows.
		if kind, label, err := model.DecodeTargetID(raw); err == nil && model.EncodeTargetID(kind, label) == raw {
			groups[raw] = label
			continue
		}
		id, err := primitive.ObjectIDFromHex(raw)
		if err != nil || id.IsZero() {
			result.Incomplete = true
			continue
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) > 0 {
		cur, err := db.Collection("asset").Find(ctx, bson.M{"_id": bson.M{"$in": ids}},
			options.Find().SetProjection(bson.M{"host": 1, "domain": 1}))
		if err != nil {
			return result, err
		}
		var rows []struct{ Host, Domain string }
		if err = cur.All(ctx, &rows); err != nil {
			return result, err
		}
		if len(rows) != len(ids) {
			result.Incomplete = true
		}
		for _, row := range rows {
			kind, label := model.ResolveAssetTarget(row.Host, row.Domain)
			if label == "" {
				result.Incomplete = true
				continue
			}
			groups[model.EncodeTargetID(kind, label)] = label
		}
	}
	if len(groups) == 0 {
		return result, nil
	}
	keys := slices.Sorted(maps.Keys(groups))
	// Only echo groups derived from caller-supplied text. Never expose the
	// group membership of selected asset IDs, including in mixed requests.
	if req.IncludeGroups && len(req.AssetIDs) == 0 {
		result.Groups = make([]adviceGroup, 0, len(keys))
		for _, id := range keys {
			result.Groups = append(result.Groups, adviceGroup{ID: id, Label: groups[id]})
		}
	}
	query := bson.M{"_id": bson.M{"$in": keys}, "archived": bson.M{"$ne": true}}
	fields := bson.M{
		"registration.asset_affiliation": 1, "registration.responsible_person": 1,
	}
	cur, err := db.Collection("asset_target_meta").Find(ctx, query,
		options.Find().SetProjection(fields).SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return result, err
	}
	var records []struct {
		ID           string                      `bson:"_id"`
		Registration model.InventoryRegistration `bson:"registration"`
	}
	if err = cur.All(ctx, &records); err != nil {
		return result, err
	}
	for _, record := range records {
		reg := record.Registration
		reg.AssetAffiliation = strings.TrimSpace(reg.AssetAffiliation)
		reg.ResponsiblePerson = strings.TrimSpace(reg.ResponsiblePerson)
		if reg.AssetAffiliation == "" && reg.ResponsiblePerson == "" {
			continue
		}
		result.Registrations = append(result.Registrations, groupReminder{
			Label: groups[record.ID], Registration: registrationReminder{InventoryRegistration: &reg},
		})
	}
	result.Missing = len(keys) - len(result.Registrations)
	return result, nil
}
