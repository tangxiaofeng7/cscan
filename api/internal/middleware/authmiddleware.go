package middleware

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"cscan/internal/model"
	"cscan/pkg/response"

	"github.com/golang-jwt/jwt/v4"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type ContextKey string

const (
	UserIdKey         ContextKey = "userId"
	UsernameKey       ContextKey = "username"
	RoleKey           ContextKey = "role"
	TokenIdKey        ContextKey = "tokenId"
	patScopesKey      ContextKey = "patScopes"
	patGrantKey       ContextKey = "patGrant"
	sessionVersionKey ContextKey = "sessionVersion"
	peerIPKey         ContextKey = "peerIp"
)

type PATIdentity struct {
	UserID, TokenID primitive.ObjectID
	Role, Status    string
	SessionVersion  int64
	Scopes          []string
	Grant           *model.APIGrant
}

type PATLookup func(ctx context.Context, token string) (PATIdentity, error)

func TokenGrant(ctx context.Context) *model.APIGrant {
	grant, _ := ctx.Value(patGrantKey).(*model.APIGrant)
	return grant
}

// PATUsageRecorder 异步记录 PAT 使用信息的回调（可不提供）
type PATUsageRecorder func(ctx context.Context, tokenId primitive.ObjectID, ip string)

// RoleAdminLookup 由调用方注入的管理员角色判定回调。
// 入参为角色名，返回该角色是否具备管理员接口权限。
type RoleAdminLookup func(ctx context.Context, role string) bool

// SessionLookup reads the current account for every browser session request.
type SessionLookup func(context.Context, primitive.ObjectID) (*model.User, error)

type sessionClaims struct {
	jwt.RegisteredClaims
	UserID         string `json:"userId"`
	Role           string `json:"role"`
	SessionVersion int64  `json:"sessionVersion"`
}

type AuthMiddleware struct {
	AccessSecret  string
	UserModel     *model.UserModel
	PATLookup     PATLookup
	PATRecorder   PATUsageRecorder
	RateLimiter   *TokenRateLimiter // PAT 认证限流器（可选）
	RoleAdmin     RoleAdminLookup   // 管理员角色判定（可选，未注入时仅认内置 admin/superadmin）
	sessionLookup SessionLookup
}

func NewAuthMiddleware(accessSecret string) *AuthMiddleware {
	return &AuthMiddleware{
		AccessSecret: accessSecret,
	}
}

// WithPAT 注入 PAT 查询与审计回调，启用 PAT 认证路径
func (m *AuthMiddleware) WithPAT(lookup PATLookup, recorder PATUsageRecorder, userModel *model.UserModel) *AuthMiddleware {
	m.PATLookup = lookup
	m.PATRecorder = recorder
	m.UserModel = userModel
	return m
}

// WithRateLimiter 注入限流器，为 PAT 认证路径提供暴力破解防护
func (m *AuthMiddleware) WithRateLimiter(limiter *TokenRateLimiter) *AuthMiddleware {
	m.RateLimiter = limiter
	return m
}

// WithRoleAdmin 注入管理员角色判定回调，使自定义角色也能被授予管理员权限
func (m *AuthMiddleware) WithRoleAdmin(lookup RoleAdminLookup) *AuthMiddleware {
	m.RoleAdmin = lookup
	return m
}

func (m *AuthMiddleware) WithSessionLookup(lookup SessionLookup) *AuthMiddleware {
	m.sessionLookup = lookup
	return m
}

func (m *AuthMiddleware) Handle(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Audit the direct peer, ignoring arbitrary text in forwarding headers.
		if host := clientIP(r); host != "" {
			r = r.WithContext(context.WithValue(r.Context(), peerIPKey, host))
		}
		var tokenStr string

		if headers := r.Header.Values("Authorization"); len(headers) == 1 {
			if scheme, value, ok := strings.Cut(headers[0], " "); ok && strings.EqualFold(scheme, "Bearer") {
				tokenStr = strings.TrimSpace(value)
			}
		}

		if tokenStr == "" || strings.ContainsAny(tokenStr, ", \t\r\n") {
			unauthorized(w, "未提供认证信息")
			return
		}

		// PAT 路径：以 cscan_pat_ 前缀开头，优先走 PAT 认证
		if strings.HasPrefix(tokenStr, model.PATPrefix) {
			if m.PATLookup == nil {
				unauthorized(w, "Token无效或已过期")
				return
			}
			m.handlePAT(w, r, tokenStr, next)
			return
		}

		// JWT 路径
		var claims sessionClaims
		token, err := jwt.ParseWithClaims(tokenStr, &claims, func(token *jwt.Token) (interface{}, error) {
			return []byte(m.AccessSecret), nil
		}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
		if err != nil || !token.Valid {
			// 区分过期 / 签名错误 / 其他无效，便于前端精准引导用户重新登录
			if ve, ok := err.(*jwt.ValidationError); ok {
				if ve.Errors&jwt.ValidationErrorExpired != 0 {
					unauthorized(w, "Token已过期，请重新登录")
					return
				}
				if ve.Errors&jwt.ValidationErrorSignatureInvalid != 0 {
					unauthorized(w, "Token签名校验失败")
					return
				}
			}
			unauthorized(w, "Token无效或已过期")
			return
		}

		uid, err := primitive.ObjectIDFromHex(claims.UserID)
		if err != nil || uid.IsZero() || claims.Role == "" || claims.ExpiresAt == nil || claims.SessionVersion < 0 {
			unauthorized(w, "登录信息无效，请重新登录")
			return
		}
		if m.sessionLookup == nil {
			sessionUnavailable(w)
			return
		}
		readCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		user, err := m.sessionLookup(readCtx, uid)
		cancel()
		if err != nil {
			sessionUnavailable(w)
			return
		}
		// Legacy accounts and JWTs both start at version zero. Sensitive changes
		// increase the version in the same write, even if a role is later restored.
		if user == nil || user.Id != uid || user.Status != model.StatusEnable ||
			user.SessionVersion != claims.SessionVersion || user.EffectiveRole() != claims.Role {
			unauthorized(w, "登录已失效，请重新登录")
			return
		}
		ctx := context.WithValue(r.Context(), UserIdKey, uid.Hex())
		ctx = context.WithValue(ctx, UsernameKey, user.Username)
		ctx = context.WithValue(ctx, RoleKey, user.EffectiveRole())
		ctx = context.WithValue(ctx, sessionVersionKey, user.SessionVersion)
		next(w, r.WithContext(ctx))
	}
}

func sessionUnavailable(w http.ResponseWriter) {
	response.StatusError(w, http.StatusServiceUnavailable, "认证服务暂时不可用，请稍后重试")
}

func (m *AuthMiddleware) handlePAT(w http.ResponseWriter, r *http.Request, tokenStr string, next http.HandlerFunc) {
	ctx := r.Context()

	// PAT 认证限流：防止暴力破解
	if m.RateLimiter != nil {
		if retry := m.RateLimiter.take("pat:" + model.HashPAT(tokenStr)); retry > 0 {
			rateLimited(w, retry, "PAT认证请求过于频繁")
			return
		}
	}

	lookupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	identity, err := m.PATLookup(lookupCtx, tokenStr)
	cancel()
	if err != nil {
		sessionUnavailable(w)
		return
	}
	uid, tokenId, role, scopes := identity.UserID, identity.TokenID, identity.Role, identity.Scopes
	if uid.IsZero() || tokenId.IsZero() {
		unauthorized(w, "Token无效或已过期")
		return
	}
	if identity.Status != model.StatusEnable {
		unauthorized(w, "Token已失效")
		return
	}
	if role == "" {
		role = "user"
	}

	if !ScopeAllowed(scopes, r.URL.Path) {
		forbidden(w, "Token不允许调用此API分组")
		return
	}

	newCtx := context.WithValue(ctx, UserIdKey, uid.Hex())
	newCtx = context.WithValue(newCtx, UsernameKey, "")
	newCtx = context.WithValue(newCtx, RoleKey, role)
	newCtx = context.WithValue(newCtx, sessionVersionKey, identity.SessionVersion)
	newCtx = context.WithValue(newCtx, TokenIdKey, tokenId.Hex())
	newCtx = context.WithValue(newCtx, patScopesKey, scopes)
	if grant := identity.Grant; grant != nil {
		if len(grant.OrgIDs) == 0 || len(grant.Routes) == 0 {
			forbidden(w, "令牌没有可用的组织授权")
			return
		}
		newCtx = context.WithValue(newCtx, patGrantKey, grant)
	}

	// 异步记录使用信息，避免阻塞请求
	if m.PATRecorder != nil {
		ip := GetPeerIP(ctx)
		go func(id primitive.ObjectID, ipStr string) {
			recCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			m.PATRecorder(recCtx, id, ipStr)
		}(tokenId, ip)
	}

	next(w, r.WithContext(newCtx))
}

func clientIP(r *http.Request) string {
	// API 也可直接访问，未配置受信代理时只记录连接对端，不能采信客户端转发头。
	if peer, err := netip.ParseAddrPort(r.RemoteAddr); err == nil {
		return peer.Addr().Unmap().WithZone("").String()
	}
	if peer, err := netip.ParseAddr(r.RemoteAddr); err == nil {
		return peer.Unmap().WithZone("").String()
	}
	return ""
}

func unauthorized(w http.ResponseWriter, msg string) {
	response.StatusError(w, http.StatusUnauthorized, msg)
}

func forbidden(w http.ResponseWriter, msg string) {
	response.StatusError(w, http.StatusForbidden, msg)
}

func GetPeerIP(ctx context.Context) string {
	address, _ := ctx.Value(peerIPKey).(string)
	return address
}

// Bind issuance to the session authenticated at request entry. A concurrent
// password or role change must never upgrade a pending issuance to a new version.
func GetSessionVersion(ctx context.Context) int64 {
	version, _ := ctx.Value(sessionVersionKey).(int64)
	return version
}

// GetUserId 从Context获取用户ID
func GetUserId(ctx context.Context) string {
	if v := ctx.Value(UserIdKey); v != nil {
		return v.(string)
	}
	return ""
}

// GetUsername 从Context获取用户名
func GetUsername(ctx context.Context) string {
	if v := ctx.Value(UsernameKey); v != nil {
		return v.(string)
	}
	return ""
}

// GetRole 从Context获取角色
func GetRole(ctx context.Context) string {
	if v := ctx.Value(RoleKey); v != nil {
		return v.(string)
	}
	return ""
}

// GetTokenId 从Context获取当前 PAT 的 tokenId（未走 PAT 认证时为空）
func GetTokenId(ctx context.Context) string {
	if v := ctx.Value(TokenIdKey); v != nil {
		return v.(string)
	}
	return ""
}

// RequireAdmin 管理员权限中间件，需要先经过认证中间件。
// 内置 admin/superadmin 直接放行；自定义角色由注入的 RoleAdmin 回调按角色标志判定。
func (m *AuthMiddleware) RequireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !m.IsAdmin(r.Context()) {
			forbidden(w, "需要管理员权限")
			return
		}
		next(w, r)
	}
}

// IsAdmin 判定当前请求上下文的角色是否具备管理员权限
func (m *AuthMiddleware) IsAdmin(ctx context.Context) bool {
	role := GetRole(ctx)
	if role == model.RoleAdmin || role == model.RoleSuperadmin {
		return true
	}
	if m.RoleAdmin == nil {
		return false
	}
	return m.RoleAdmin(ctx, role)
}
