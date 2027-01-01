package logic

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type MCPServiceQuery struct {
	Page     int    `json:"page"`
	PageSize int    `json:"pageSize"`
	Keyword  string `json:"keyword"`
	Active   bool   `json:"active"`
}

type MCPServiceRow struct {
	model.MCPService
	Clients int64 `json:"clients"`
}

type MCPServiceList struct {
	types.BaseResp
	Total    int64             `json:"total"`
	List     []MCPServiceRow   `json:"list"`
	OrgNames map[string]string `json:"orgNames"`
}

func ListMCPServices(ctx context.Context, s *svc.ServiceContext, actor *model.User, req MCPServiceQuery) (MCPServiceList, error) {
	out := MCPServiceList{List: []MCPServiceRow{}, OrgNames: map[string]string{}}
	if !mcpAdmin(ctx, actor) {
		out.Code, out.Msg = 403, "没有服务管理权限"
		return out, nil
	}
	if req.Page < 1 || req.Page > 1000000 || req.PageSize < 1 || req.PageSize > 100 || len(req.Keyword) > 160 || strings.ContainsRune(req.Keyword, 0) {
		out.Code, out.Msg = 400, "服务筛选条件无效"
		return out, nil
	}
	filter := bson.M{}
	if actor.Role != model.RoleSuperadmin {
		filter["owner_id"] = actor.Id
	}
	if req.Active {
		filter["enabled"], filter["live.version"] = true, bson.M{"$gt": 0}
	}
	if term := strings.TrimSpace(req.Keyword); term != "" {
		rx := primitive.Regex{Pattern: regexp.QuoteMeta(term), Options: "i"}
		matches := bson.A{bson.M{"live.name": rx}, bson.M{"draft.name": rx}}
		if id, ok := model.MCPServiceID(term); ok {
			matches = append(matches, bson.M{"_id": id})
		}
		filter["$or"] = matches
	}
	coll := s.MongoDB.Collection(model.MCPServices)
	total, err := coll.CountDocuments(ctx, filter)
	if err != nil {
		return out, err
	}
	out.Total = total
	if total == 0 {
		return out, nil
	}
	opts := options.Find().SetSkip(int64(req.Page-1) * int64(req.PageSize)).SetLimit(int64(req.PageSize)).
		SetSort(bson.D{{Key: "update_time", Value: -1}, {Key: "_id", Value: -1}})
	if req.Active {
		opts.SetProjection(bson.M{"draft": 0, "history": 0})
	}
	cur, err := coll.Find(ctx, filter, opts)
	if err != nil {
		return out, err
	}
	var docs []model.MCPService
	if err := cur.All(ctx, &docs); err != nil {
		return out, err
	}
	ids := make([]string, 0, len(docs))
	orgs := make(map[primitive.ObjectID]bool)
	remember := func(spec *model.MCPServiceSpec) {
		if spec != nil {
			for _, raw := range spec.OrgIDs {
				if id, err := primitive.ObjectIDFromHex(raw); err == nil {
					orgs[id] = true
				}
			}
		}
	}
	for _, doc := range docs {
		ids = append(ids, doc.ID.Hex())
		remember(doc.Draft)
		if doc.Live != nil {
			remember(&doc.Live.MCPServiceSpec)
		}
		for _, release := range doc.History {
			remember(&release.MCPServiceSpec)
		}
	}
	if len(orgs) > 0 && !req.Active {
		orgIDs := make([]primitive.ObjectID, 0, len(orgs))
		for id := range orgs {
			orgIDs = append(orgIDs, id)
		}
		rows, err := model.FindGrantOrganizations(ctx, s.MongoDB, orgIDs)
		if err != nil {
			return out, err
		}
		for _, org := range rows {
			out.OrgNames[org.ID.Hex()] = org.Name
		}
	}
	counts := make(map[string]int64)
	if len(ids) > 0 && !req.Active {
		match := LegacyMCPClientFilter(actor)
		match["mcp_service_id"] = bson.M{"$in": ids}
		cursor, err := s.UserTokenModel.Collection().Aggregate(ctx, bson.A{
			bson.M{"$match": match},
			bson.M{"$group": bson.M{"_id": "$mcp_service_id", "count": bson.M{"$sum": 1}}},
		})
		if err != nil {
			return out, err
		}
		var rows []struct {
			ID    string `bson:"_id"`
			Count int64  `bson:"count"`
		}
		if err := cursor.All(ctx, &rows); err != nil {
			return out, err
		}
		for _, row := range rows {
			counts[row.ID] = row.Count
		}
	}
	for _, doc := range docs {
		out.List = append(out.List, MCPServiceRow{MCPService: doc, Clients: counts[doc.ID.Hex()]})
	}
	return out, nil
}

type MCPServiceChange struct {
	ID        string                `json:"id"`
	Operation string                `json:"operation"`
	Revision  *int64                `json:"revision"`
	Draft     *model.MCPServiceSpec `json:"draft"`
	Version   int64                 `json:"version"`
}

type MCPServiceResult struct {
	types.BaseResp
	Service *model.MCPService `json:"service,omitempty"`
}

func ChangeMCPService(ctx context.Context, s *svc.ServiceContext, actor *model.User, req MCPServiceChange) (out MCPServiceResult, err error) {
	fail := func(code int, msg string) (MCPServiceResult, error) {
		return MCPServiceResult{BaseResp: types.BaseResp{Code: code, Msg: msg}}, nil
	}
	if !mcpAdmin(ctx, actor) {
		return fail(403, "没有服务管理权限")
	}
	event := model.MCPAudit{Action: "service." + req.Operation, ActorId: middleware.GetUserId(ctx), ServiceID: req.ID}
	defer func() {
		code := out.Code
		if err != nil {
			code = 503
		}
		recordClientChange(ctx, s, event, code)
	}()
	if req.Revision == nil || *req.Revision < 0 || (req.ID == "" && (req.Operation != "save" || *req.Revision != 0)) {
		return fail(400, "服务 ID、操作或版本无效")
	}
	now := time.Now()
	doc := &model.MCPService{ID: primitive.NewObjectID(), OwnerID: actor.Id, CreateTime: now, History: []model.MCPRelease{}}
	if req.ID != "" {
		if _, ok := model.MCPServiceID(req.ID); !ok {
			return fail(400, "服务 ID 无效")
		}
		doc, err = model.ReadMCPService(ctx, s.MongoDB, req.ID)
		if err != nil {
			return out, err
		}
		if doc == nil || !doc.CanManage(actor) {
			return fail(404, "服务不存在或不可访问")
		}
		if doc.Revision <= 0 || doc.Revision != *req.Revision {
			return fail(409, "服务已被修改，请刷新后重试")
		}
	}
	event.ServiceID = doc.ID.Hex()
	next, err := doc.Next(req.Operation, req.Draft, req.Version, actor.Id.Hex(), now)
	if err != nil {
		return fail(400, "请核对服务名称、组织、工具和版本")
	}
	spec := next.Draft
	if req.Operation != "save" {
		spec = &next.Live.MCPServiceSpec
		event.Version = next.Live.Version
	}
	if req.Operation != "pause" {
		if check := validateMCPOrgs(ctx, s, spec.OrgIDs); check.Code != 0 {
			return fail(check.Code, check.Msg)
		}
		cfg, err := model.LoadMCPConfig(ctx, s.MongoDB)
		if err != nil {
			return out, err
		}
		if slices.ContainsFunc(spec.AllowedTools, func(name string) bool { return !slices.Contains(cfg.AllowedTools, name) }) {
			return fail(400, "所选工具已被全局策略禁用")
		}
	}
	event.OrgIDs, event.AllowedTools, event.Enabled = spec.OrgIDs, spec.AllowedTools, &next.Enabled
	write := func() error { return model.WriteMCPService(ctx, s.MongoDB, next) }
	// Pausing must still work when an organization is no longer available.
	if req.Operation == "pause" {
		err = write()
	} else {
		err = s.OrganizationModel.WithGrantReferences(ctx, spec.OrgIDs, model.MCPServices, next.ID, write)
	}
	if errors.Is(err, model.ErrGrantOrgUnavailable) {
		return fail(409, "组织已变化，请重新核对授权")
	}
	if errors.Is(err, model.ErrMCPConflict) {
		return fail(409, "服务已被修改，请刷新后重试")
	} else if err != nil {
		return out, err
	}
	out.Service = &next
	return out, nil
}

func clientServices(ctx context.Context, s *svc.ServiceContext, clients []mcpClientDoc) (map[string]model.MCPService, error) {
	var ids []primitive.ObjectID
	for _, doc := range clients {
		if id, ok := model.MCPServiceID(doc.MCPServiceID); ok {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	cur, err := s.MongoDB.Collection(model.MCPServices).Find(ctx, bson.M{"_id": bson.M{"$in": ids}},
		options.Find().SetProjection(bson.M{"live": 1, "revision": 1, "owner_id": 1, "enabled": 1}))
	if err != nil {
		return nil, err
	}
	var rows []model.MCPService
	if err := cur.All(ctx, &rows); err != nil {
		return nil, err
	}
	out := make(map[string]model.MCPService, len(rows))
	for _, row := range rows {
		out[row.ID.Hex()] = row
	}
	return out, nil
}

func validateServiceGrant(ctx context.Context, s *svc.ServiceContext, actor *model.User, id string, orgIDs []string) types.BaseResp {
	_, result := resolveServiceGrant(ctx, s, actor, id, orgIDs)
	return result
}

func resolveServiceGrant(ctx context.Context, s *svc.ServiceContext, actor *model.User, id string, orgIDs []string) (*model.MCPService, types.BaseResp) {
	if id == "" {
		return nil, types.BaseResp{}
	}
	service, err := model.ReadMCPService(ctx, s.MongoDB, id)
	if err != nil && !errors.Is(err, model.ErrMCPInvalid) {
		return nil, types.BaseResp{Code: 503, Msg: "无法核验服务授权"}
	}
	if service == nil || !service.CanManage(actor) || !service.Active() {
		return nil, types.BaseResp{Code: 400, Msg: "请选择已发布并启用的服务"}
	}
	for _, org := range orgIDs {
		if !slices.Contains(service.Live.OrgIDs, org) {
			return nil, types.BaseResp{Code: 400, Msg: "授权不能超出原服务的组织范围"}
		}
	}
	return service, types.BaseResp{}
}
