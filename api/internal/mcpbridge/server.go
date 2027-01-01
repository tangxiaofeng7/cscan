// Package mcpbridge provides the read-only cscan inventory MCP endpoint.
package mcpbridge

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/internal/model"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/mongo/readpref"
)

type service struct {
	db       *mongo.Database
	tokens   *model.UserTokenModel
	users    *model.UserModel
	personal personalSource
}

type identity struct {
	user, token   primitive.ObjectID
	session       int64
	organizations []model.Organization
	ip, client    string
	serviceID     string
	version       int64
	config        model.MCPConfig
	detailAllowed bool
	reason        string
}

type identityKey struct{}

// A secondary may still show an organization as enabled after revocation.
func (s *service) organizationCollection() *mongo.Collection {
	return s.db.Collection("organization", options.Collection().SetReadPreference(readpref.Primary()))
}

func caller(ctx context.Context) identity {
	return ctx.Value(identityKey{}).(identity)
}

var (
	denied      = errors.New("resource unavailable")
	disabled    = errors.New("MCP disabled")
	unavailable = errors.New("inventory temporarily unavailable")
)

func InventoryTransportAvailable() bool { return localInventoryTransport() }

// New returns the endpoint and the cleanup for its per-client rate limiter.
func New(ctx *svc.ServiceContext) (http.HandlerFunc, func()) {
	return newService(ctx).endpoint()
}

func newService(ctx *svc.ServiceContext) *service {
	return &service{db: ctx.MongoDB, tokens: ctx.UserTokenModel, users: ctx.UserModel, personal: personalReads(ctx)}
}

func (s *service) endpoint() (http.HandlerFunc, func()) {
	limiter := middleware.NewTokenRateLimiter(600, time.Minute)
	return s.handler(s.server(), limiter), limiter.Stop
}

func (s *service) server() *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "cscan", Version: "1.6.0"}, nil)
	register(server, "list_projects", "List authorized projects grouped by tag. Each child value is a project ID.", s.projectGroups)
	register(server, "list_projects_data", "List authorized cscan organizations and inventory counts.", s.projects)
	register(server, "get_project", "Read authorized project metadata and ownership scope.", s.metadata)
	register(server, "list_tasks", "List task metadata and the total matching count. Use the full name for filter.task.", s.tasks)
	register(server, "get_task", "Get task status, progress, timestamps and project by task ID.", s.getTask)
	register(server, "get_inventory_summary", "Count records, tasks, distinct IPs and registered business applications for an authorized organization id. An optional taskId limits counts to that task and its linked applications.", s.summary)
	register(server, "count_assets", "Count manual inventory by type (asset, app, subdomain, RootDomain or IPAsset). Supply filter.project with one project ID or filter.task with one full task name.", s.countAssets)
	register(server, "list_assets", "Page through manual inventory (asset, app or subdomain) on an internal network. Supply filter.project with one project ID or filter.task with one full task name.", s.listAssets)
	register(server, "get_asset_detail", "Read one manual service using asset_type=asset and its list_assets sourceId. Same fields and network rules as list_assets.", s.assetDetail)
	registerInsights(server, s)
	registerJobs(server, s)
	registerRecon(server, s)
	server.AddReceivingMiddleware(s.toolPolicy)
	return server
}

// The SDK replaces Cache-Control after authentication. Apply the inventory
// policy at the point where JSON or streaming headers are committed.
type inventoryResponse struct{ http.ResponseWriter }

func (w inventoryResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w inventoryResponse) preventStorage() {
	w.Header().Set("Cache-Control", "no-store, no-transform")
}

func (w inventoryResponse) WriteHeader(status int) {
	w.preventStorage()
	w.ResponseWriter.WriteHeader(status)
}

func (w inventoryResponse) Write(data []byte) (int, error) {
	w.preventStorage()
	return w.ResponseWriter.Write(data)
}

func (w inventoryResponse) FlushError() error {
	w.preventStorage()
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Each HTTP request has a new principal. No session retains a grant across revocation.
func (s *service) handler(server *mcp.Server, limiter *middleware.TokenRateLimiter) http.HandlerFunc {
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return func(w http.ResponseWriter, r *http.Request) {
		keys := r.Header.Values("X-API-Key")
		r.Header.Del("X-API-Key") // Keep credentials out of framework error dumps.
		w.Header().Set("Cache-Control", "no-store")
		if len(r.Header.Values("Origin")) != 0 || r.URL.RawQuery != "" {
			http.Error(w, "server-to-server requests only", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			http.Error(w, "POST required", http.StatusMethodNotAllowed)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		ip, _, _ := net.SplitHostPort(r.RemoteAddr)
		if !limiter.Allow(ip) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "too many requests", http.StatusTooManyRequests)
			return
		}
		p, err := s.authorize(ctx, keys, ip, r.URL.EscapedPath())
		if err != nil {
			slog.Warn("cscan.mcp.auth", "ip", ip, "user_id", p.user.Hex(), "token_id", p.token.Hex(), "outcome", err.Error())
			outcome := "denied"
			if errors.Is(err, unavailable) {
				outcome = "error"
				http.Error(w, unavailable.Error(), http.StatusServiceUnavailable)
			} else if errors.Is(err, disabled) {
				http.Error(w, denied.Error(), http.StatusForbidden)
			} else {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
			}
			s.audit(ctx, p, "auth", outcome, p.ids())
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		h.ServeHTTP(inventoryResponse{w}, r.WithContext(context.WithValue(ctx, identityKey{}, p)))
	}
}

func (s *service) authorize(ctx context.Context, keys []string, ip, path string) (identity, error) {
	p := identity{ip: ip}
	if len(keys) != 1 {
		return p, denied
	}
	prefix := model.PATPrefix
	if strings.HasPrefix(keys[0], model.MCPKeyPrefix) {
		prefix = model.MCPKeyPrefix
	}
	if !strings.HasPrefix(keys[0], prefix) || len(keys[0]) != len(prefix)+43 {
		return p, denied
	}
	pat, err := s.tokens.FindByHash(ctx, model.HashPAT(keys[0]))
	if err != nil {
		return p, unavailable
	}
	if pat != nil {
		p.user, p.token, p.client, p.serviceID = pat.UserId, pat.Id, pat.Name, pat.MCPServiceID
	}
	if !validPAT(pat, time.Now()) || !pat.AcceptsMCPKey(prefix) || path != model.MCPEndpoint(p.serviceID) {
		return p, denied
	}
	orgIDs := pat.MCPOrgIDs
	if pat.MCPGrant.LegacyOrgIDs != nil {
		orgIDs = model.IntersectMCP(orgIDs, pat.MCPGrant.LegacyOrgIDs)
	}
	ids, err := model.MCPOrganizations(orgIDs)
	if err != nil {
		return p, denied
	}
	user, err := s.users.FindSessionByID(ctx, pat.UserId)
	if err != nil {
		return p, unavailable
	}
	if !pat.MatchesOwner(user) || !user.IsSuperadmin() {
		return p, denied
	}
	p.session = user.SessionVersion
	role := &model.Role{Name: user.Role}
	if user.Role == model.RoleAdmin {
		role, err = model.NewRoleModel(s.db).FindByName(ctx, user.Role)
		if err != nil {
			return p, unavailable
		}
		if role == nil || role.Name != user.Role || !slices.Contains(role.MenuPaths, "/settings-mcp") {
			return p, denied
		}
	}
	if p.serviceID != "" {
		if _, ok := model.MCPServiceID(p.serviceID); !ok {
			return p, denied
		}
		doc, err := model.ReadMCPService(ctx, s.db, p.serviceID)
		if err != nil {
			return p, unavailable
		}
		if doc == nil || !doc.CanManage(user) || !doc.Active() {
			return p, disabled
		}
		p.version = doc.Live.Version
		global, err := model.LoadMCPConfig(ctx, s.db)
		if err != nil {
			return p, unavailable
		}
		var authorized []string
		authorized, p.config = doc.Intersect(orgIDs, global)
		if !p.config.Enabled {
			return p, disabled
		}
		ids, err = model.GrantOrganizations(authorized)
		if err != nil {
			return p, denied
		}
	}
	cursor, err := s.organizationCollection().Find(ctx, bson.M{
		"_id": bson.M{"$in": ids}, "status": model.StatusEnable,
	}, options.Find().SetProjection(bson.M{"name": 1, "business_apps": 1}).SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return p, unavailable
	}
	defer cursor.Close(ctx)
	if err := cursor.All(ctx, &p.organizations); err != nil {
		return p, unavailable
	}
	if len(p.organizations) == 0 {
		return p, denied
	}
	if p.serviceID == "" {
		p.config, err = model.LoadMCPConfig(ctx, s.db)
		if err != nil {
			return p, unavailable
		}
	}
	if !p.config.Enabled {
		return p, disabled
	}
	p.detailAllowed = localInventoryTransport()
	p.config.AllowedTools = middleware.MCPAllowedTools(role, model.IntersectMCP(p.config.AllowedTools, pat.MCPGrant.Tools), p.detailAllowed)
	now := time.Now()
	if pat.LastUsedAt == nil || now.Sub(*pat.LastUsedAt) > time.Minute || pat.LastUsedIP != ip {
		if err := s.tokens.UpdateLastUsed(ctx, pat.Id, ip, now); err != nil {
			slog.Warn("cscan.mcp.usage", "token_id", p.token.Hex(), "outcome", "write failed")
		}
	}
	return p, nil
}

func validPAT(pat *model.UserToken, now time.Time) bool {
	return pat != nil && pat.APIGrant == nil && pat.Status == model.StatusEnable && len(pat.Scopes) == 1 && pat.Scopes[0] == model.MCPScope &&
		(pat.ExpiresAt == nil || pat.ExpiresAt.After(now))
}

func (s *service) audit(ctx context.Context, p identity, action, outcome string, orgs []string) {
	model.RecordMCPAudit(ctx, s.db, model.MCPAudit{
		Action: action, Outcome: outcome, ActorId: p.user.Hex(), TokenId: p.token.Hex(),
		ClientName: p.client, IP: p.ip, OrgIDs: orgs, ServiceID: p.serviceID, Version: p.version, Reason: p.reason,
	})
}

// Only a typed handler can provide resolved organization IDs. Middleware also
// sees denied and malformed calls that never reach a typed handler.
type toolUse struct {
	orgs []string
	err  error
}
type toolUseKey struct{}

func (s *service) toolPolicy(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != "tools/list" && method != "tools/call" {
			return next(ctx, method, req)
		}
		p := caller(ctx)
		allowed := func(name string) bool {
			return p.config.Enabled && slices.Contains(p.config.AllowedTools, name)
		}
		if method == "tools/list" {
			result, err := next(ctx, method, req)
			if list, ok := result.(*mcp.ListToolsResult); ok && list != nil {
				list.Tools = slices.DeleteFunc(list.Tools, func(t *mcp.Tool) bool { return !allowed(t.Name) })
			}
			return result, err
		}

		name := "unknown"
		if params, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && params != nil && slices.Contains(model.MCPTools(), params.Name) {
			name = params.Name
		}
		var use toolUse
		var result mcp.Result
		var err error
		if allowed(name) {
			result, err = next(context.WithValue(ctx, toolUseKey{}, &use), method, req)
			// Schema diagnostics can include the rejected arguments. Do not
			// echo arbitrary user data, queries, targets or task IDs in
			// personal or surface tool errors.
			call, _ := result.(*mcp.CallToolResult)
			if (model.IsPersonalTool(name) || strings.HasPrefix(name, "list_surface_")) && (err != nil || call == nil || call.IsError) {
				rejected := &mcp.CallToolResult{}
				if !errors.Is(use.err, unavailable) {
					use.err = denied
				}
				rejected.SetError(use.err)
				result, err = rejected, nil
			}
			p.reason = "resource"
		} else {
			p.reason = "grant"
			if !p.detailAllowed && (name == "list_assets" || name == "get_asset_detail") {
				p.reason = "transport"
			}
			rejected := &mcp.CallToolResult{}
			rejected.SetError(denied)
			result = rejected
		}
		outcome, message := "denied", denied.Error()
		if err != nil || errors.Is(use.err, unavailable) {
			outcome, message = "error", unavailable.Error()
		} else if call, ok := result.(*mcp.CallToolResult); ok && call != nil && !call.IsError && use.err == nil {
			outcome, message = "success", "ok"
		}
		slog.Info("cscan.mcp.read", "user_id", p.user.Hex(), "token_id", p.token.Hex(), "tool", name, "organization_ids", use.orgs, "outcome", message)
		s.audit(ctx, p, name, outcome, use.orgs)
		return result, err
	}
}

func register[I, O any](server *mcp.Server, name, description string, fn func(context.Context, I) (O, []string, error)) {
	var input I
	var schema any
	if custom, ok := any(input).(interface{ inputSchema() map[string]any }); ok {
		schema = custom.inputSchema()
	}
	registerSchema(server, name, description, schema, fn)
}

func registerSchema[I, O any](server *mcp.Server, name, description string, schema any, fn func(context.Context, I) (O, []string, error)) {
	closed := false
	mcp.AddTool(server, &mcp.Tool{Name: name, Description: description, InputSchema: schema,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in I) (*mcp.CallToolResult, O, error) {
			out, orgs, err := fn(ctx, in)
			use := ctx.Value(toolUseKey{}).(*toolUse)
			use.orgs, use.err = orgs, err
			return nil, out, err
		})
}
