package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/mongo/readconcern"
	"go.mongodb.org/mongo-driver/mongo/readpref"
	"go.mongodb.org/mongo-driver/mongo/writeconcern"
	"golang.org/x/crypto/bcrypt"
)

const (
	UserCollection = "user"

	StatusEnable  = "enable"
	StatusDisable = "disable"
)

type User struct {
	Id             primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	Username       string             `bson:"username" json:"username"`
	Password       string             `bson:"password" json:"-"`
	Role           string             `bson:"role,omitempty" json:"role"`
	Status         string             `bson:"status" json:"status"`
	FirstDeploy    bool               `bson:"first_deploy,omitempty" json:"-"` // 仅初次安装注册的账号参与唯一约束
	SessionVersion int64              `bson:"session_version,omitempty" json:"-"`
	EditRevision   string             `bson:"account_revision,omitempty" json:"-"`
	Avatar         string             `bson:"avatar,omitempty" json:"avatar"`
	Email          string             `bson:"email,omitempty" json:"email,omitempty"`
	Phone          string             `bson:"phone,omitempty" json:"phone,omitempty"`
	ScanConfig     string             `bson:"scan_config" json:"scanConfig"` // 用户默认扫描配置JSON
	LastLoginTime  *time.Time         `bson:"last_login_time" json:"lastLoginTime"`
	CreateTime     time.Time          `bson:"create_time" json:"createTime"`
	UpdateTime     time.Time          `bson:"update_time" json:"updateTime"`
	OnboardingDone bool               `bson:"onboarding_done,omitempty" json:"onboardingDone"` // 首次引导是否已完成（T4.2）
}

// IsSuperadmin 判断用户是否为管理员角色（superadmin 或 admin，状态/角色受保护，禁止降级）
func (u *User) IsSuperadmin() bool {
	return u != nil && (u.Role == RoleSuperadmin || u.Role == RoleAdmin)
}

func (u *User) EffectiveRole() string {
	if u.Role == "" {
		return RoleUser
	}
	return u.Role
}

type UserModel struct {
	coll *mongo.Collection
}

func NewUserModel(db *mongo.Database) *UserModel {
	return &UserModel{
		coll: db.Collection(UserCollection),
	}
}

func (m *UserModel) Insert(ctx context.Context, doc *User) error {
	if doc.Id.IsZero() {
		doc.Id = primitive.NewObjectID()
	}
	now := time.Now()
	doc.CreateTime = now
	doc.UpdateTime = now
	hashed, err := HashPassword(doc.Password)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	doc.Password = hashed
	_, err = m.coll.InsertOne(ctx, doc)
	return err
}

func (m *UserModel) FindByUsername(ctx context.Context, username string) (*User, error) {
	var doc User
	err := m.coll.FindOne(ctx, bson.M{"username": username}).Decode(&doc)
	if err != nil {
		if err == mongo.ErrNoDocuments {
			return nil, nil // 用户不存在，返回nil而不是错误
		}
		return nil, err // 其他错误
	}
	return &doc, nil
}

// Use the same padding for new names and stored names. MongoDB's default
// trim set omits some Unicode spaces, and browsers trim the BOM as well.
const usernamePadding = "\x00\t\n\v\f\r \u0085\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

func TrimUsername(name string) string {
	return strings.Trim(name, usernamePadding)
}

func trimmedUsernameExpr() bson.M {
	return bson.M{"$cond": bson.A{
		bson.M{"$eq": bson.A{bson.M{"$type": "$username"}, "string"}},
		bson.M{"$trim": bson.M{"input": "$username", "chars": usernamePadding}},
		"",
	}}
}

// UsernameTaken also checks pre-upgrade accounts whose stored names include
// surrounding whitespace. Never silently merge or rename those accounts.
func (m *UserModel) UsernameTaken(ctx context.Context, username string, except primitive.ObjectID) (bool, error) {
	// Reserve exact matches even on a malformed array-valued record.
	filter := bson.M{"$or": bson.A{
		bson.M{"username": username},
		bson.M{"$expr": bson.M{"$eq": bson.A{trimmedUsernameExpr(), bson.M{"$literal": username}}}},
	}}
	if !except.IsZero() {
		filter["_id"] = bson.M{"$ne": except}
	}
	err := m.coll.FindOne(ctx, filter, options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
	if err == mongo.ErrNoDocuments {
		return false, nil
	}
	return err == nil, err
}

// FindSessionByID intentionally omits credentials, avatar and profile data.
func (m *UserModel) FindSessionByID(ctx context.Context, oid primitive.ObjectID) (*User, error) {
	var user User
	opts := options.FindOne().SetProjection(bson.M{"username": 1, "role": 1, "status": 1, "session_version": 1})
	err := m.coll.FindOne(ctx, bson.M{"_id": oid}, opts).Decode(&user)
	if err == mongo.ErrNoDocuments {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// FindProfileByID fetches only profile fields and the session revision
// required to verify this read. Credentials and account settings stay in storage.
func (m *UserModel) FindProfileByID(ctx context.Context, oid primitive.ObjectID) (*User, error) {
	var user User
	opts := options.FindOne().SetProjection(bson.M{
		"_id": 1, "username": 1, "role": 1, "status": 1, "session_version": 1,
		"email": 1, "phone": 1, "avatar": 1, "create_time": 1, "last_login_time": 1,
	})
	err := m.coll.FindOne(ctx, bson.M{"_id": oid}, opts).Decode(&user)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &user, nil
}

func (m *UserModel) FindById(ctx context.Context, id string) (*User, error) {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return nil, err
	}
	return m.FindByObjectId(ctx, oid)
}

// FindByObjectId 通过 ObjectID 查询用户（中间件 / PAT 路径使用）
func (m *UserModel) FindByObjectId(ctx context.Context, oid primitive.ObjectID) (*User, error) {
	var doc User
	err := m.coll.FindOne(ctx, bson.M{"_id": oid}).Decode(&doc)
	if err != nil {
		if err == mongo.ErrNoDocuments {
			return nil, nil
		}
		return nil, err
	}
	return &doc, nil
}

// Find 仅供账号目录使用，不读取凭据、个人资料和会话信息。
func (m *UserModel) Find(ctx context.Context, filter bson.M, page, pageSize int) ([]User, error) {
	page, pageSize = NormalizePage(page, pageSize)
	opts := options.Find().SetProjection(bson.M{
		"_id": 1, "username": 1, "role": 1, "status": 1, "avatar": 1, "account_revision": 1,
	})
	if page > 0 && pageSize > 0 {
		opts.SetSkip(int64((page - 1) * pageSize))
		opts.SetLimit(int64(pageSize))
	}
	opts.SetSort(bson.D{{Key: "create_time", Value: -1}, {Key: "_id", Value: -1}})

	cursor, err := m.coll.Find(ctx, filter, opts)
	if err != nil {
		return nil, err
	}
	// Cursor.All owns cleanup, including when iteration or decoding fails.

	var docs []User
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}

func (m *UserModel) Count(ctx context.Context, filter bson.M) (int64, error) {
	return m.coll.CountDocuments(ctx, filter)
}

// 数组中包含旧状态或版本不代表账号仍然可用。旧账号缺失的版本按零处理。
func accountSessionMatches(status string, version int64) bson.M {
	return bson.M{"$eq": bson.A{
		bson.A{"$status", bson.M{"$ifNull": bson.A{"$session_version", int64(0)}}},
		bson.M{"$literal": bson.A{status, version}},
	}}
}

func accountFilter(previous *User, update bson.M) bson.M {
	filter := bson.M{"_id": previous.Id, "role": previous.Role, "status": previous.Status, "session_version": TokenVersionFilter(previous.SessionVersion)}
	if previous.Role == "" {
		filter["role"] = bson.M{"$in": bson.A{"", nil}}
	}
	// 并发修改公开资料不会递增会话版本。重命名后需重新核对对象，
	// 未提交头像的操作则保留并发更新的头像。
	current := bson.A{bson.M{"$ifNull": bson.A{"$role", ""}}, bson.M{"$ifNull": bson.A{"$account_revision", ""}}}
	expected := bson.A{previous.Role, previous.EditRevision}
	if _, rename := update["username"]; rename || previous.Username != "" {
		current = append(current, "$username")
		expected = append(expected, previous.Username)
	}
	if _, edit := update["avatar"]; edit {
		current = append(current, bson.M{"$ifNull": bson.A{"$avatar", ""}})
		expected = append(expected, previous.Avatar)
	}
	filter["$expr"] = bson.M{"$and": bson.A{
		accountSessionMatches(previous.Status, previous.SessionVersion),
		bson.M{"$eq": bson.A{current, bson.M{"$literal": expected}}},
	}}
	return filter
}

// UpdateAccount changes authorization state and revokes browser sessions
// atomically. Cosmetic edits leave sessions intact.
func (m *UserModel) UpdateAccount(ctx context.Context, previous *User, update bson.M) error {
	status, changeStatus := update["status"]
	role, changeRole := update["role"]
	_, changePassword := update["password"]
	// 即使目录字段未变，改密等写入也应使之前的管理表单失效。
	update["account_revision"] = primitive.NewObjectID().Hex()
	update["update_time"] = time.Now()
	write := bson.M{"$set": update}
	if changePassword || (changeStatus && status != previous.Status) || (changeRole && role != previous.EffectiveRole()) {
		write["$inc"] = bson.M{"session_version": int64(1)}
	}
	result, err := m.coll.UpdateOne(ctx, accountFilter(previous, update), write)
	if err == nil && result.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

func (m *UserModel) UpdatePassword(ctx context.Context, previous *User, newPassword string) error {
	hashed, err := HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("hash password: %w", err)
	}
	return m.UpdateAccount(ctx, previous, bson.M{"password": hashed})
}

// Legacy clients can keep saving until the first revision-aware update.
// Every write, including a legacy write, invalidates earlier snapshots.
func (m *UserModel) UpdateScanConfig(ctx context.Context, id string, version int64, config, revision string) (string, error) {
	filter, err := selfFilter(id, version)
	if err != nil {
		return "", err
	}
	next := primitive.NewObjectID().Hex()
	set := bson.M{"scan_config": config, "scan_config_revision": next}
	switch revision {
	case "":
		filter["scan_config_guarded"] = bson.M{"$exists": false}
	case "initial":
		filter["scan_config_revision"] = bson.M{"$exists": false}
		filter["scan_config_guarded"] = bson.M{"$exists": false}
	default:
		filter["scan_config_revision"] = revision
	}
	if revision != "" {
		set["scan_config_guarded"] = true
	}
	if err := m.writeSelf(ctx, filter, set); err != nil {
		return "", err
	}
	return next, nil
}

// Bind each operation to the account revision authenticated at request entry.
func selfFilter(id string, version int64) (bson.M, error) {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return nil, err
	}
	if oid.IsZero() || version < 0 {
		return nil, mongo.ErrNoDocuments
	}
	return bson.M{
		"_id": oid, "status": StatusEnable, "session_version": TokenVersionFilter(version),
		"$expr": accountSessionMatches(StatusEnable, version),
	}, nil
}

func (m *UserModel) updateSelf(ctx context.Context, id string, version int64, set bson.M) error {
	filter, err := selfFilter(id, version)
	if err != nil {
		return err
	}
	return m.writeSelf(ctx, filter, set)
}

func (m *UserModel) writeSelf(ctx context.Context, filter, set bson.M) error {
	set["update_time"] = time.Now()
	result, err := m.coll.UpdateOne(ctx, filter, bson.M{"$set": set})
	if err == nil && result.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

// SetOnboardingDone 仅置位，不覆盖其它字段。
func (m *UserModel) SetOnboardingDone(ctx context.Context, id string, version int64) error {
	return m.updateSelf(ctx, id, version, bson.M{"onboarding_done": true})
}

func (m *UserModel) GetOnboardingDone(ctx context.Context, id string, version int64) (bool, error) {
	filter, err := selfFilter(id, version)
	if err != nil {
		return false, err
	}
	opts := options.FindOne().SetProjection(bson.M{"onboarding_done": 1, "_id": 0})
	var user User
	if err := m.coll.FindOne(ctx, filter, opts).Decode(&user); err != nil {
		return false, err
	}
	return user.OnboardingDone, nil
}

// UpdateProfileFields 只更改已提交字段。空字符串明确清除，nil 保留现值。
func (m *UserModel) UpdateProfileFields(ctx context.Context, id string, version int64, username string, email, phone, avatar *string) error {
	set := bson.M{}
	// 目录资料即使改回原值也要让旧确认失效，单独更新联系方式不影响管理操作。
	if username != "" || avatar != nil {
		set["account_revision"] = primitive.NewObjectID().Hex()
	}
	if username != "" {
		set["username"] = username
	}
	for key, value := range map[string]*string{"email": email, "phone": phone, "avatar": avatar} {
		if value != nil {
			set[key] = *value
		}
	}
	return m.updateSelf(ctx, id, version, set)
}

func (m *UserModel) GetScanConfig(ctx context.Context, id string, version int64) (string, string, error) {
	filter, err := selfFilter(id, version)
	if err != nil {
		return "", "", err
	}
	opts := options.FindOne().SetProjection(bson.M{"scan_config": 1, "scan_config_revision": 1, "_id": 0})
	var snapshot struct {
		Config   string `bson:"scan_config" json:"config"`
		Revision string `bson:"scan_config_revision" json:"revision"`
	}
	if err := m.coll.FindOne(ctx, filter, opts).Decode(&snapshot); err != nil {
		return "", "", err
	}
	if snapshot.Revision == "" {
		snapshot.Revision = "initial"
	}
	return snapshot.Config, snapshot.Revision, nil
}

func (m *UserModel) UpdateLoginTime(ctx context.Context, id string) error {
	oid, err := primitive.ObjectIDFromHex(id)
	if err != nil {
		return err
	}
	now := time.Now()
	_, err = m.coll.UpdateOne(ctx, bson.M{"_id": oid}, bson.M{"$set": bson.M{"last_login_time": now}})
	return err
}

var ErrLastAdministrator = errors.New("last active administrator")

func (m *UserModel) DeleteAccount(ctx context.Context, previous *User) error {
	filter := accountFilter(previous, nil)
	filter["username"] = previous.Username
	if previous.IsSuperadmin() && previous.Status == StatusEnable {
		return m.deleteAdministrator(ctx, previous, filter)
	}
	return deleteCheckedUser(ctx, m.coll, filter)
}

func deleteCheckedUser(ctx context.Context, users *mongo.Collection, filter bson.M) error {
	result, err := users.DeleteOne(ctx, filter)
	if err == nil && result.DeletedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

// 只有未预约或已超时的有效标记可以被接管。普通等值条件也能命中数组成员。
func removalMarkerFilter(expired *primitive.ObjectID) bson.M {
	markerTypes := bson.A{"null", "missing"}
	var marker any
	if expired != nil {
		markerTypes = bson.A{"objectId"}
		marker = bson.M{"$gt": primitive.NilObjectID, "$lt": *expired}
	}
	return bson.M{
		"admin_removal": marker,
		"$expr":         bson.M{"$in": bson.A{bson.M{"$type": "$admin_removal"}, markerTypes}},
	}
}

func administratorSurvivor(previous *User, expired *primitive.ObjectID) bson.M {
	roles := bson.A{RoleSuperadmin}
	if previous.Role == RoleAdmin {
		roles = append(roles, RoleAdmin)
	}
	filter := removalMarkerFilter(expired)
	filter["_id"] = bson.M{"$ne": previous.Id}
	filter["status"] = StatusEnable
	filter["$expr"] = bson.M{"$and": bson.A{
		filter["$expr"],
		bson.M{"$eq": bson.A{bson.M{"$type": "$_id"}, "objectId"}},
		bson.M{"$ne": bson.A{"$_id", primitive.NilObjectID}},
		bson.M{"$ne": bson.A{trimmedUsernameExpr(), ""}},
		bson.M{"$in": bson.A{"$role", roles}},
		bson.M{"$eq": bson.A{"$status", StatusEnable}},
		bson.M{"$in": bson.A{bson.M{"$type": "$session_version"}, bson.A{"long", "int", "null", "missing"}}},
		bson.M{"$gte": bson.A{bson.M{"$ifNull": bson.A{"$session_version", 0}}, 0}},
	}}
	return filter
}

// A pending removal cannot serve as the surviving administrator for another
// concurrent request, including requests processed by a different API process.
// The final delete is fenced by the same unique marker, even after a timeout.
func (m *UserModel) deleteAdministrator(ctx context.Context, previous *User, filter bson.M) error {
	// A weaker URI default could let a later count observe an older snapshot.
	// Bind the write and the survivor check to a causally consistent session.
	wc := writeconcern.Majority()
	wc.WTimeout = 5 * time.Second
	users, err := m.coll.Clone(options.Collection().SetReadPreference(readpref.Primary()).
		SetWriteConcern(wc).SetReadConcern(readconcern.Majority()))
	if err != nil {
		return err
	}
	session, err := users.Database().Client().StartSession(options.Session().SetCausalConsistency(true))
	if err != nil {
		return err
	}
	defer session.EndSession(ctx)
	ctx = mongo.NewSessionContext(ctx, session)
	marker := primitive.NewObjectID()
	owned := bson.M{"$eq": bson.A{"$admin_removal", marker}}
	release := bson.M{"_id": previous.Id, "admin_removal": marker, "$expr": owned}
	deleted := false
	defer func() {
		if !deleted {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			if _, releaseErr := users.UpdateOne(cleanup, release,
				bson.M{"$unset": bson.M{"admin_removal": ""}}); releaseErr != nil {
				logx.Errorf("administrator reservation cleanup failed: %T", releaseErr)
			}
		}
	}()
	expired := primitive.NewObjectIDFromTimestamp(time.Now().Add(-2 * time.Minute))
	filter["$or"] = bson.A{removalMarkerFilter(nil), removalMarkerFilter(&expired)}
	reserved, err := users.UpdateOne(ctx, filter, bson.M{"$set": bson.M{"admin_removal": marker}})
	if err != nil {
		return err
	}
	if reserved.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	delete(filter, "$or")
	filter["admin_removal"] = marker
	filter["$expr"] = bson.M{"$and": bson.A{filter["$expr"], owned}}
	survivor := administratorSurvivor(previous, nil)
	others, err := users.CountDocuments(ctx, survivor, options.Count().SetLimit(1))
	if err != nil {
		return err
	}
	if others == 0 {
		// A crashed process may have left a marker behind. Revoke expired
		// reservations in storage before counting the recovered users.
		recovered, err := users.UpdateMany(ctx, administratorSurvivor(previous, &expired),
			bson.M{"$unset": bson.M{"admin_removal": ""}})
		if err != nil {
			return err
		}
		if recovered.ModifiedCount > 0 {
			others, err = users.CountDocuments(ctx, survivor, options.Count().SetLimit(1))
			if err != nil {
				return err
			}
		}
		if others == 0 {
			return ErrLastAdministrator
		}
	}
	err = deleteCheckedUser(ctx, users, filter)
	deleted = err == nil
	return err
}

// VerifyPassword 验证用户名和密码。
// 返回值：
//   - user: 用户信息（认证成功时非 nil）
//   - ok: 认证是否成功（用户存在 + 密码正确 + 用户启用）
//   - err: 非 nil 表示基础设施错误（如 MongoDB 故障、context 超时），调用方必须将其与认证失败区分开
//
// 重要：err != nil 时 ok 一定为 false，但 ok == false 不代表 err != nil。
// 调用方应优先检查 err，再检查 ok。
func (m *UserModel) VerifyPassword(ctx context.Context, username, password string) (*User, bool, error) {
	name := strings.TrimSpace(username)
	if name == "" {
		return nil, false, nil
	}
	// An exact match takes precedence for legacy padded names, even when
	// another account has the trimmed name.
	user, err := m.FindByUsername(ctx, username)
	if err == nil && user == nil && name != username {
		user, err = m.FindByUsername(ctx, name)
	}
	if err != nil {
		return nil, false, err
	}
	if user == nil {
		return nil, false, nil
	}
	if !CheckPassword(password, user.Password) {
		return nil, false, nil
	}
	if user.Status != StatusEnable {
		return user, false, nil
	}
	return user, true, nil
}

func HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

// ValidatePasswordStrength 验证密码强度：至少8位，含大小写和数字
func ValidatePasswordStrength(password string) error {
	if len(password) > 72 {
		return fmt.Errorf("密码长度不能超过72字节")
	}
	if utf8.RuneCountInString(password) < 8 {
		return fmt.Errorf("密码长度不能少于8位")
	}
	hasUpper, hasLower, hasDigit := false, false, false
	for _, c := range password {
		switch {
		case c >= 'A' && c <= 'Z':
			hasUpper = true
		case c >= 'a' && c <= 'z':
			hasLower = true
		case c >= '0' && c <= '9':
			hasDigit = true
		}
	}
	if !hasUpper || !hasLower || !hasDigit {
		return fmt.Errorf("密码必须包含大写字母、小写字母和数字")
	}
	return nil
}

// CheckPassword 验证密码是否正确
func CheckPassword(password, hashedPassword string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hashedPassword), []byte(password))
	return err == nil
}
