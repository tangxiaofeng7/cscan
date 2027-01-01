package handler

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type mcpPage struct {
	Page int64 `json:"page"`
	Size int64 `json:"pageSize"`
}

func (p mcpPage) valid() bool {
	return p.Page > 0 && p.Page <= 100000 && p.Size > 0 && p.Size <= 100
}

type mcpRows[T any] struct {
	types.BaseResp
	Total int64 `json:"total"`
	List  []T   `json:"list"`
}

type auditQuery struct {
	mcpPage
	Service string `json:"serviceId"`
	Token   string `json:"tokenId"`
	Action  string `json:"action"`
	Outcome string `json:"outcome"`
	Start   int64  `json:"start"`
	End     int64  `json:"end"`
}

func (q auditQuery) filter(user *model.User) (bson.M, bool) {
	if !q.valid() || q.Start < 0 || q.End < 0 || q.End > 0 && q.End < q.Start {
		return nil, false
	}
	f := bson.M{}
	if user.Role != model.RoleSuperadmin {
		f["actor_id"] = user.Id.Hex()
	}
	if q.Token != "" {
		id, err := primitive.ObjectIDFromHex(q.Token)
		if err != nil || id.IsZero() || id.Hex() != q.Token {
			return nil, false
		}
		f["token_id"] = q.Token
	}
	if q.Service != "" {
		if _, ok := model.MCPServiceID(q.Service); !ok {
			return nil, false
		}
		f["service_id"] = q.Service
	}
	if q.Action != "" {
		switch q.Action {
		case "config", "auth", "client.create", "client.enable", "client.disable", "client.scope", "unknown":
		case "service.save", "service.publish", "service.pause", "service.resume", "service.rollback":
		default:
			if !slices.Contains(model.MCPTools(), q.Action) {
				return nil, false
			}
		}
		f["action"] = q.Action
	}
	if q.Outcome != "" {
		if !slices.Contains([]string{"denied", "success", "error"}, q.Outcome) {
			return nil, false
		}
		f["outcome"] = q.Outcome
	}
	period := bson.M{}
	if q.Start > 0 {
		period["$gte"] = q.Start
	}
	if q.End > 0 {
		period["$lte"] = q.End
	}
	if len(period) > 0 {
		f["at"] = period
	}
	return f, true
}

type auditRow struct {
	model.MCPAudit `bson:",inline"`
	Actor          string `json:"actor"`
}

func listMCPAudit(ctx context.Context, s *svc.ServiceContext, user *model.User, q auditQuery) (mcpRows[auditRow], error) {
	out := mcpRows[auditRow]{List: []auditRow{}}
	filter, valid := q.filter(user)
	if !valid {
		out.Code, out.Msg = 400, "审计筛选条件无效"
		return out, nil
	}
	coll := s.MongoDB.Collection("mcp_audit")
	total, err := coll.CountDocuments(ctx, filter)
	if err != nil {
		return out, err
	}
	out.Total = total
	opts := options.Find().SetSort(bson.D{{Key: "at", Value: -1}, {Key: "_id", Value: -1}}).SetSkip((q.Page - 1) * q.Size).SetLimit(q.Size)
	cursor, err := coll.Find(ctx, filter, opts)
	if err != nil {
		return out, err
	}
	defer cursor.Close(ctx)
	if err = cursor.All(ctx, &out.List); err != nil {
		return out, err
	}
	// Resolve display names in one projection. Keep immutable IDs if a user has since been removed.
	ids := []primitive.ObjectID{}
	for i := range out.List {
		item := &out.List[i]
		item.ClientName = model.MCPAuditClientName(item.ClientName)
		if id, err := primitive.ObjectIDFromHex(item.ActorId); err == nil && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	users, err := s.MongoDB.Collection(model.UserCollection).Find(ctx, bson.M{"_id": bson.M{"$in": ids}}, options.Find().SetProjection(bson.M{"username": 1}))
	if err != nil {
		return out, err
	}
	defer users.Close(ctx)
	var actors []model.User
	if err = users.All(ctx, &actors); err != nil {
		return out, err
	}
	names := map[string]string{}
	for _, actor := range actors {
		names[actor.Id.Hex()] = actor.Username
	}
	for i := range out.List {
		out.List[i].Actor = names[out.List[i].ActorId]
	}
	return out, nil
}

type scopeQuery struct {
	mcpPage
	Keyword string `json:"keyword"`
}

type scopeRow struct {
	ID      string `bson:"_id" json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Clients int64  `json:"clients"`
	Active  int64  `json:"active"`
}

// Start from the caller's grants, not the organization directory. Keep disabled
// and deleted organizations visible for cleanup without granting access to them.
func listMCPScopes(ctx context.Context, s *svc.ServiceContext, user *model.User, q scopeQuery) (mcpRows[scopeRow], error) {
	out := mcpRows[scopeRow]{List: []scopeRow{}}
	keyword := strings.TrimSpace(q.Keyword)
	if !q.valid() || len(keyword) > 256 || strings.ContainsRune(keyword, 0) {
		out.Code, out.Msg = 400, "访问范围筛选条件无效"
		return out, nil
	}
	enabled := bson.M{"$and": bson.A{
		bson.M{"$eq": bson.A{"$status", model.StatusEnable}},
		bson.M{"$gt": bson.A{bson.M{"$size": "$current_owner"}, 0}},
		bson.M{"$or": bson.A{
			bson.M{"$eq": bson.A{bson.M{"$ifNull": bson.A{"$expires_at", nil}}, nil}},
			bson.M{"$gt": bson.A{"$expires_at", time.Now()}},
		}},
	}}
	// Count a standalone client as before. For a bound client, compare each
	// grant with the current release, including changes made after issuance.
	inService := bson.M{"$or": bson.A{
		bson.M{"$eq": bson.A{bson.M{"$ifNull": bson.A{"$mcp_service_id", ""}}, ""}},
		bson.M{"$in": bson.A{"$mcp_org_ids", bson.M{"$ifNull": bson.A{bson.M{"$first": "$service.orgs"}, bson.A{}}}}},
	}}
	pipe := bson.A{
		bson.M{"$match": logic.LegacyMCPClientFilter(user)},
		// Keep historical grants in totals, but never count a revoked token as active.
		bson.M{"$lookup": bson.M{
			"from": model.UserCollection, "as": "current_owner",
			"let": bson.M{"owner": "$user_id", "version": bson.M{"$ifNull": bson.A{"$session_version", 0}}},
			"pipeline": bson.A{
				bson.M{"$match": bson.M{
					"status": model.StatusEnable, "role": bson.M{"$in": bson.A{model.RoleAdmin, model.RoleSuperadmin}},
					"$expr": bson.M{"$and": bson.A{
						bson.M{"$eq": bson.A{"$_id", "$$owner"}},
						bson.M{"$gte": bson.A{"$$version", 0}},
						bson.M{"$eq": bson.A{bson.M{"$ifNull": bson.A{"$session_version", 0}}, "$$version"}},
					}},
				}},
				bson.M{"$project": bson.M{"_id": 1}},
			},
		}},
		bson.M{"$project": bson.M{
			"mcp_org_ids": 1, "mcp_service_id": 1, "enabled": enabled,
			"service_oid": bson.M{"$convert": bson.M{"input": "$mcp_service_id", "to": "objectId", "onError": nil, "onNull": nil}},
		}},
		bson.M{"$lookup": bson.M{
			"from": model.MCPServices, "localField": "service_oid", "foreignField": "_id", "as": "service",
			"pipeline": bson.A{
				bson.M{"$match": bson.M{"enabled": true, "live.version": bson.M{"$gt": 0}}},
				bson.M{"$project": bson.M{"orgs": "$live.org_ids"}},
			},
		}},
		bson.M{"$unwind": "$mcp_org_ids"},
		bson.M{"$set": bson.M{"active": bson.M{"$cond": bson.A{bson.M{"$and": bson.A{"$enabled", inService}}, 1, 0}}}},
		bson.M{"$group": bson.M{"_id": "$mcp_org_ids", "clients": bson.M{"$sum": 1}, "active": bson.M{"$sum": "$active"}}},
		bson.M{"$set": bson.M{"oid": bson.M{"$convert": bson.M{"input": "$_id", "to": "objectId", "onError": nil, "onNull": nil}}}},
		bson.M{"$lookup": bson.M{"from": "organization", "localField": "oid", "foreignField": "_id", "as": "org"}},
		bson.M{"$project": bson.M{
			"clients": 1, "name": bson.M{"$first": "$org.name"}, "status": bson.M{"$first": "$org.status"},
			"active": bson.M{"$cond": bson.A{bson.M{"$eq": bson.A{bson.M{"$first": "$org.status"}, model.StatusEnable}}, "$active", 0}},
		}},
	}
	if keyword != "" {
		rx := primitive.Regex{Pattern: regexp.QuoteMeta(keyword), Options: "i"}
		pipe = append(pipe, bson.M{"$match": bson.M{"$or": bson.A{bson.M{"name": rx}, bson.M{"_id": rx}}}})
	}
	pipe = append(pipe, bson.M{"$facet": bson.M{
		"count": bson.A{bson.M{"$count": "n"}},
		"list":  bson.A{bson.M{"$sort": bson.D{{Key: "name", Value: 1}, {Key: "_id", Value: 1}}}, bson.M{"$skip": (q.Page - 1) * q.Size}, bson.M{"$limit": q.Size}},
	}})
	cur, err := s.UserTokenModel.Collection().Aggregate(ctx, pipe)
	if err != nil {
		return out, err
	}
	defer cur.Close(ctx)
	var rows []struct {
		Count []struct{ N int64 }
		List  []scopeRow
	}
	if err = cur.All(ctx, &rows); err != nil {
		return out, err
	}
	if len(rows) > 0 && len(rows[0].Count) > 0 {
		out.Total = rows[0].Count[0].N
		out.List = rows[0].List
	}
	return out, nil
}
