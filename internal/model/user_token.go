package model

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	PATPrefix        = "cscan_pat_"
	MCPKeyPrefix     = "cscan_mcp_"
	MCPScope         = "mcp:read"
	MaxGrantOrgs     = 100
	MaxMCPOrgs       = MaxGrantOrgs
	MaxTokensPerUser = 10
)

// APIGrant is embedded so the credential and its resource ceiling are issued
// atomically. Only legacy and explicitly account-wide tokens have no grant.
type APIGrant struct {
	OrgIDs []string `bson:"org_ids" json:"orgIds"`
	Routes []string `bson:"routes" json:"routes"`
}

type UserToken struct {
	Id             primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	UserId         primitive.ObjectID `bson:"user_id" json:"userId"`
	SessionVersion int64              `bson:"session_version" json:"-"`
	QuotaSlot      int                `bson:"quota_slot,omitempty" json:"-"`
	Name           string             `bson:"name" json:"name"`
	TokenHash      string             `bson:"token_hash" json:"-"`
	Prefix         string             `bson:"prefix" json:"prefix"`
	Scopes         []string           `bson:"scopes,omitempty" json:"scopes,omitempty"`
	APIGrant       *APIGrant          `bson:"api_grant,omitempty" json:"apiGrant,omitempty"`
	MCPGrant       *MCPGrant          `bson:"mcp_grant,omitempty" json:"-"`
	MCPGrantFrozen bool               `bson:"mcp_grant_frozen,omitempty" json:"-"`
	MCPServiceID   string             `bson:"mcp_service_id,omitempty" json:"serviceId,omitempty"`
	MCPOrgIDs      []string           `bson:"mcp_org_ids,omitempty" json:"mcpOrgIds,omitempty"`
	ExpiresAt      *time.Time         `bson:"expires_at,omitempty" json:"expiresAt,omitempty"`
	LastUsedAt     *time.Time         `bson:"last_used_at,omitempty" json:"lastUsedAt,omitempty"`
	LastUsedIP     string             `bson:"last_used_ip,omitempty" json:"lastUsedIp,omitempty"`
	Status         string             `bson:"status" json:"status"`
	CreateTime     time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime     time.Time          `bson:"update_time" json:"updateTime"`
}

type UserTokenModel struct {
	coll            *mongo.Collection
	indexMu         sync.Mutex
	indexReady      bool
	indexBuilding   bool
	indexRetryAfter time.Time
}

// The account update is the revocation boundary, even if the secondary
// token-status write fails. Legacy accounts and tokens use version zero.
func (t *UserToken) MatchesOwner(owner *User) bool {
	return t != nil && owner != nil && !t.UserId.IsZero() && t.UserId == owner.Id &&
		owner.Status == StatusEnable && t.SessionVersion >= 0 && t.SessionVersion == owner.SessionVersion
}

func TokenVersionFilter(version int64) any {
	if version == 0 {
		return bson.M{"$in": bson.A{int64(0), nil}}
	}
	return version
}

func MCPOrganizations(raw []string) ([]primitive.ObjectID, error) {
	return GrantOrganizations(raw)
}

// GrantOrganizations rejects ambiguous or unbounded grants at issuance and use.
func GrantOrganizations(raw []string) ([]primitive.ObjectID, error) {
	if len(raw) < 1 || len(raw) > MaxGrantOrgs {
		return nil, fmt.Errorf("请选择 1 到 %d 个授权组织", MaxGrantOrgs)
	}
	ids := make([]primitive.ObjectID, len(raw))
	seen := make(map[primitive.ObjectID]bool)
	for i, value := range raw {
		id, err := primitive.ObjectIDFromHex(value)
		if err != nil || id.IsZero() || id.Hex() != value || seen[id] {
			return nil, errors.New("授权组织 ID 无效或重复")
		}
		ids[i], seen[id] = id, true
	}
	return ids, nil
}

type GrantOrganization struct {
	ID     primitive.ObjectID `bson:"_id" json:"id"`
	Name   string             `bson:"name" json:"name"`
	Status string             `bson:"status" json:"status"`
}

// Read only the fields needed by a grant, never the organization's app registry.
func FindGrantOrganizations(ctx context.Context, db *mongo.Database, ids []primitive.ObjectID) ([]GrantOrganization, error) {
	cursor, err := NewOrganizationModel(db).coll.Find(ctx, bson.M{"_id": bson.M{"$in": ids}},
		options.Find().SetProjection(bson.M{"name": 1, "status": 1}).SetSort(bson.D{{Key: "_id", Value: 1}}))
	if err != nil {
		return nil, err
	}
	var rows []GrantOrganization
	err = cursor.All(ctx, &rows)
	return rows, err
}

func NewUserTokenModel(db *mongo.Database) *UserTokenModel {
	m := &UserTokenModel{coll: db.Collection("user_tokens")}
	// A failed startup check is retried by issuance and reactivation.
	_ = m.ensureTokenIndexes(context.Background())
	return m
}

var errTokenIndexesUnavailable = errors.New("token indexes unavailable")

// A conflicting or unavailable unique index must fail closed. Only one
// request retries after a failure. Other requests never wait behind DDL.
func (m *UserTokenModel) ensureTokenIndexes(parent context.Context) error {
	m.indexMu.Lock()
	if m.indexReady {
		m.indexMu.Unlock()
		return nil
	}
	if m.indexBuilding || time.Now().Before(m.indexRetryAfter) || parent.Err() != nil {
		m.indexMu.Unlock()
		return errTokenIndexesUnavailable
	}
	m.indexBuilding = true
	m.indexMu.Unlock()

	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	_, err := m.coll.Indexes().CreateMany(ctx, []mongo.IndexModel{
		{Keys: bson.D{{Key: "token_hash", Value: 1}}, Options: options.Index().SetUnique(true)},
		{Keys: bson.D{{Key: "user_id", Value: 1}, {Key: "session_version", Value: 1}, {Key: "quota_slot", Value: 1}},
			Options: options.Index().SetName("active_token_slot").SetUnique(true).SetPartialFilterExpression(
				bson.M{"status": StatusEnable, "quota_slot": bson.M{"$exists": true}})},
	})
	m.indexMu.Lock()
	m.indexBuilding = false
	m.indexReady = err == nil
	if err != nil {
		m.indexRetryAfter = time.Now().Add(5 * time.Second)
	}
	m.indexMu.Unlock()
	if err != nil {
		logx.Errorf("[UserTokenModel] ensure token indexes failed: %T", err)
		return errTokenIndexesUnavailable
	}
	return nil
}

func (m *UserTokenModel) Collection() *mongo.Collection {
	return m.coll
}

// RemoveLegacyPlainTokens permanently removes PAT plaintext left by older releases.
// The existence filter makes this migration safe to run on every startup.
func (m *UserTokenModel) RemoveLegacyPlainTokens(ctx context.Context) (int64, error) {
	result, err := m.coll.UpdateMany(
		ctx,
		bson.M{"plain_token": bson.M{"$exists": true}},
		bson.M{"$unset": bson.M{"plain_token": ""}},
	)
	if err != nil {
		return 0, err
	}
	return result.ModifiedCount, nil
}

func (m *UserTokenModel) Insert(ctx context.Context, doc *UserToken) error {
	if doc.Id.IsZero() {
		doc.Id = primitive.NewObjectID()
	}
	now := time.Now()
	doc.CreateTime = now
	doc.UpdateTime = now
	if doc.Status == "" {
		doc.Status = StatusEnable
	}
	if doc.Scopes == nil {
		doc.Scopes = []string{"*"}
	}
	if doc.MCPGrant != nil {
		doc.MCPGrantFrozen = true
	}
	insert := func(slot int) error {
		doc.QuotaSlot = slot
		write := func() error {
			_, err := m.coll.InsertOne(ctx, doc)
			return err
		}
		orgs := doc.MCPOrgIDs
		if doc.APIGrant != nil {
			if len(orgs) != 0 || len(doc.APIGrant.OrgIDs) == 0 {
				return ErrGrantOrgUnavailable
			}
			orgs = doc.APIGrant.OrgIDs
		}
		if len(orgs) == 0 {
			return write()
		}
		return NewOrganizationModel(m.coll.Database()).WithGrantReferences(ctx, orgs, m.coll.Name(), doc.Id, write)
	}
	if doc.Status != StatusEnable {
		return insert(0)
	}
	return m.withQuota(ctx, doc.UserId, doc.SessionVersion, insert)
}

func (m *UserTokenModel) FindByHash(ctx context.Context, hash string) (*UserToken, error) {
	var doc UserToken
	err := m.coll.FindOne(ctx, bson.M{"token_hash": hash}).Decode(&doc)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, nil
		}
		return nil, err
	}
	return &doc, nil
}

// TokenListRow isolates optional usage data on read-only pages. A malformed
// grant, owner or credential version must still fail decoding.
type TokenListRow struct {
	UserToken `bson:",inline" json:"-"`
	UsageIP   bson.RawValue `bson:"last_used_ip" json:"-"`
	UsageAt   bson.RawValue `bson:"last_used_at" json:"-"`
}

func (row *TokenListRow) DisplayToken() *UserToken {
	if ip, ok := row.UsageIP.StringValueOK(); ok && net.ParseIP(ip) != nil {
		row.LastUsedIP = ip
	}
	var at time.Time
	if !row.UsageAt.IsZero() && row.UsageAt.Unmarshal(&at) == nil && !at.IsZero() {
		row.LastUsedAt = &at
	}
	return &row.UserToken
}

func (m *UserTokenModel) FindByUserId(ctx context.Context, userId primitive.ObjectID) ([]*UserToken, error) {
	opts := options.Find().SetProjection(bson.M{"token_hash": 0, "plain_token": 0}).SetSort(bson.D{{Key: "create_time", Value: -1}})
	cursor, err := m.coll.Find(ctx, bson.M{"user_id": userId}, opts)
	if err != nil {
		return nil, err
	}
	// Cursor.All closes the cursor, including on a decoding error.
	var rows []TokenListRow
	if err := cursor.All(ctx, &rows); err != nil {
		return nil, err
	}
	docs := make([]*UserToken, len(rows))
	for i := range rows {
		docs[i] = rows[i].DisplayToken()
	}
	return docs, nil
}

func (m *UserTokenModel) FindByIdAndUserId(ctx context.Context, id, userId primitive.ObjectID) (*UserToken, error) {
	var doc UserToken
	err := m.coll.FindOne(ctx, bson.M{"_id": id, "user_id": userId}).Decode(&doc)
	if err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return nil, nil
		}
		return nil, err
	}
	return &doc, nil
}

func (m *UserTokenModel) UpdateLastUsed(ctx context.Context, id primitive.ObjectID, ip string, at time.Time) error {
	// 异步审计可能乱序到达。IP 和时间必须属于同一次请求，也不能回退状态修改时间。
	_, err := m.coll.UpdateOne(ctx, bson.M{"_id": id, "$or": bson.A{
		bson.M{"last_used_at": nil},
		bson.M{"last_used_at": bson.M{"$lt": at}},
	}}, bson.M{
		"$set": bson.M{"last_used_at": at, "last_used_ip": ip},
		"$max": bson.M{"update_time": at},
	})
	return err
}

// RevokeThroughVersion follows the atomic account rotation. A slower cleanup
// must not disable tokens issued after that rotation or a subsequent one.
// Return only MCP clients disabled by this write. The unique marker prevents
// concurrent rotations and manual disables from producing duplicate audit rows.
func (m *UserTokenModel) RevokeThroughVersion(ctx context.Context, userId primitive.ObjectID, previous int64) ([]UserToken, error) {
	rotation := primitive.NewObjectID()
	res, err := m.coll.UpdateMany(
		ctx,
		bson.M{
			"user_id": userId, "status": StatusEnable,
			"$or": bson.A{
				bson.M{"session_version": bson.M{"$lte": previous}},
				bson.M{"session_version": nil}, // Legacy records are version zero.
			},
		},
		bson.M{"$set": bson.M{"status": StatusDisable, "update_time": time.Now(), "password_revocation": rotation}},
	)
	if err != nil || res.ModifiedCount == 0 {
		return nil, err
	}
	cursor, err := m.coll.Find(ctx, bson.M{
		"user_id": userId, "password_revocation": rotation, "scopes": bson.A{MCPScope},
	}, options.Find().SetProjection(bson.M{"_id": 1, "name": 1, "mcp_org_ids": 1, "mcp_service_id": 1}))
	if err != nil {
		return nil, err
	}
	var clients []UserToken
	if err := cursor.All(ctx, &clients); err != nil {
		return nil, err
	}
	return clients, nil
}

func (m *UserTokenModel) CountByUserId(ctx context.Context, userId primitive.ObjectID, sessionVersion int64) (int64, error) {
	return m.coll.CountDocuments(ctx, activeTokenFilter(userId, sessionVersion))
}

func activeTokenFilter(userId primitive.ObjectID, sessionVersion int64) bson.M {
	// Null also matches the omitted expiration field on permanent records.
	return bson.M{
		"user_id": userId, "status": StatusEnable,
		"session_version": TokenVersionFilter(sessionVersion),
		"$or":             bson.A{bson.M{"expires_at": nil}, bson.M{"expires_at": bson.M{"$gt": time.Now()}}},
	}
}

func (t *UserToken) Expired(now time.Time) bool {
	return t.ExpiresAt != nil && !t.ExpiresAt.After(now)
}

func GeneratePAT() (string, error) {
	return generateKey(PATPrefix)
}

func GenerateMCPKey() (string, error) {
	return generateKey(MCPKeyPrefix)
}

func generateKey(prefix string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate pat: %w", err)
	}
	return prefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

func HashPAT(token string) string {
	sum := sha256.Sum256([]byte(token))
	return fmt.Sprintf("%x", sum[:])
}

func PATPrefixOf(token string) string {
	if len(token) <= 12 {
		return token
	}
	return token[:12]
}
