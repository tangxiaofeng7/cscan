package model

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/mongo/readpref"
)

const (
	RoleCollection = "role"

	// 内置角色名，与 user.role 字段取值一致
	RoleSuperadmin = "superadmin"
	RoleAdmin      = "admin"
	RoleUser       = "user"
)

// Role 角色定义
type Role struct {
	Revision     string      `bson:"revision,omitempty" json:"revision"`
	Id           interface{} `bson:"_id,omitempty" json:"id"`
	Name         string      `bson:"name" json:"name"`                // 角色名: superadmin / admin / user / 自定义
	DisplayName  string      `bson:"display_name" json:"displayName"` // 显示名
	Description  string      `bson:"description,omitempty" json:"description"`
	MenuPaths    []string    `bson:"menu_paths" json:"menuPaths"`       // 可访问的菜单路径列表
	IsBuiltIn    bool        `bson:"is_built_in" json:"isBuiltIn"`      // 是否内置角色（内置角色不允许删除）
	IsSuperadmin bool        `bson:"is_superadmin" json:"isSuperadmin"` // 是否拥有管理员接口权限
	CreateTime   time.Time   `bson:"create_time" json:"createTime"`
	UpdateTime   time.Time   `bson:"update_time" json:"updateTime"`

	// Separate from the role editor's revision. A completed assignment
	// invalidates a pending deletion, not an administrator's menu draft.
	AssignmentRevision string `bson:"assignment_revision,omitempty" json:"-"`
}

// RoleModel 角色数据访问
type RoleModel struct {
	coll *mongo.Collection
}

func NewRoleModel(db *mongo.Database) *RoleModel {
	return &RoleModel{
		coll: db.Collection(RoleCollection),
	}
}

func (m *RoleModel) EnsureIndexes() error {
	return m.EnsureUniqueName(context.Background())
}

func (m *RoleModel) EnsureUniqueName(ctx context.Context) error {
	idx := mongo.IndexModel{
		Keys:    bson.D{{Key: "name", Value: 1}},
		Options: options.Index().SetUnique(true),
	}
	_, err := m.coll.Indexes().CreateOne(ctx, idx)
	if !isIndexConflictError(err) {
		return err
	}
	// Older deployments may have named the index explicitly. Ask MongoDB
	// to verify the full definition under that name, including uniqueness.
	cursor, listErr := m.coll.Indexes().List(ctx)
	if listErr != nil {
		return listErr
	}
	var indexes []struct {
		Name   string `bson:"name"`
		Keys   bson.D `bson:"key"`
		Unique bool   `bson:"unique"`
	}
	if listErr = cursor.All(ctx, &indexes); listErr != nil {
		return listErr
	}
	for _, existing := range indexes {
		if existing.Unique && len(existing.Keys) == 1 && existing.Keys[0].Key == "name" {
			idx.Options.SetName(existing.Name)
			if _, err = m.coll.Indexes().CreateOne(ctx, idx); err == nil {
				return nil
			}
		}
	}
	return err
}

func (m *RoleModel) FindByName(ctx context.Context, name string) (*Role, error) {
	// Older databases may still have duplicate names if index creation failed.
	// Neither permissions nor edits may depend on which record MongoDB returns first.
	cursor, err := m.coll.Find(ctx, bson.M{"name": name}, options.Find().SetLimit(2))
	if err != nil {
		return nil, err
	}
	var roles []Role
	if err := cursor.All(ctx, &roles); err != nil {
		return nil, err
	}
	if len(roles) == 0 {
		return nil, nil
	}
	if len(roles) != 1 || roles[0].Name != name {
		return nil, errors.New("ambiguous role name")
	}
	return &roles[0], nil
}

func (m *RoleModel) FindAll(ctx context.Context) ([]Role, error) {
	cursor, err := m.coll.Find(ctx, bson.M{}, options.Find().SetSort(bson.D{{Key: "is_built_in", Value: -1}, {Key: "name", Value: 1}}))
	if err != nil {
		return nil, err
	}
	// Cursor.All owns cleanup, including when iteration or decoding fails.
	var docs []Role
	if err = cursor.All(ctx, &docs); err != nil {
		return nil, err
	}
	return docs, nil
}

func (m *RoleModel) Insert(ctx context.Context, doc *Role) error {
	now := time.Now()
	doc.Revision = primitive.NewObjectID().Hex()
	doc.CreateTime = now
	doc.UpdateTime = now
	_, err := m.coll.InsertOne(ctx, doc)
	return err
}

// Existing roles get a real revision on their first guarded write.
func (r *Role) EditRevision() string {
	if r.Revision == "" {
		return "initial"
	}
	return r.Revision
}

func (r *Role) editFilter(deleting bool) bson.M {
	filter := bson.M{"_id": r.Id, "name": r.Name, "revision": r.Revision}
	if r.Revision == "" {
		filter["revision"] = bson.M{"$in": bson.A{nil, ""}}
	}
	// Older writers may not advance revision. Compare the exact snapshot,
	// including array shape, without interpreting labels as field references.
	current := bson.A{
		"$name", bson.M{"$ifNull": bson.A{"$revision", ""}},
		bson.M{"$ifNull": bson.A{"$display_name", ""}}, bson.M{"$ifNull": bson.A{"$description", ""}},
		bson.M{"$ifNull": bson.A{"$is_built_in", false}}, bson.M{"$ifNull": bson.A{"$is_superadmin", false}},
		bson.M{"$ifNull": bson.A{"$menu_paths", nil}},
	}
	expected := bson.A{r.Name, r.Revision, r.DisplayName, r.Description, r.IsBuiltIn, r.IsSuperadmin, r.MenuPaths}
	if deleting {
		if r.AssignmentRevision == "" {
			filter["assignment_revision"] = bson.M{"$exists": false}
		} else {
			current = append(current, "$assignment_revision")
			expected = append(expected, r.AssignmentRevision)
		}
	}
	filter["$expr"] = bson.M{"$eq": bson.A{current, bson.M{"$literal": expected}}}
	return filter
}

func (m *RoleModel) Update(ctx context.Context, role *Role, update bson.M) error {
	update["update_time"] = time.Now()
	update["revision"] = primitive.NewObjectID().Hex()
	result, err := m.coll.UpdateOne(ctx, role.editFilter(false), bson.M{"$set": update})
	if err == nil && result.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

func (m *RoleModel) Delete(ctx context.Context, role *Role) error {
	filter := role.editFilter(true)
	filter["$or"] = bson.A{
		bson.M{"pending_assignments": bson.M{"$exists": false}},
		bson.M{"pending_assignments": bson.M{"$size": 0}},
	}
	result, err := m.coll.DeleteOne(ctx, filter)
	if err == nil && result.DeletedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

// ReserveAssignment pins the exact role authorized for the account write.
// Deletion checks both pending reservations and completions since its read.
func (m *RoleModel) ReserveAssignment(ctx context.Context, role *Role, userID primitive.ObjectID) (primitive.ObjectID, error) {
	id := primitive.NewObjectID()
	marker := bson.M{"id": id, "user_id": userID}
	result, err := m.coll.UpdateOne(ctx, role.editFilter(false), bson.M{"$push": bson.M{"pending_assignments": marker}})
	if err != nil {
		return primitive.NilObjectID, err
	}
	if result.MatchedCount == 0 {
		return primitive.NilObjectID, mongo.ErrNoDocuments
	}
	return id, nil
}

func (m *RoleModel) FinishAssignment(ctx context.Context, role *Role, id primitive.ObjectID) error {
	filter := bson.M{"_id": role.Id, "name": role.Name, "pending_assignments.id": id}
	result, err := m.coll.UpdateOne(ctx, filter, bson.M{
		"$pull": bson.M{"pending_assignments": bson.M{"id": id}},
		"$set":  bson.M{"assignment_revision": id.Hex()},
	})
	if err == nil && result.MatchedCount == 0 {
		return mongo.ErrNoDocuments
	}
	return err
}

// EnsureBuiltInRoles 初始化内置角色。
// 已存在的角色只补齐内置标记与管理员标记，不覆盖管理员已调整过的 menu_paths；
// superadmin 例外——始终强制全量菜单，避免误配置把自己锁在系统外。
func (m *RoleModel) EnsureBuiltInRoles(ctx context.Context) error {
	// Never update an arbitrary built-in role after a failed index migration.
	if err := m.EnsureUniqueName(ctx); err != nil {
		return err
	}
	all := MenuPathList()
	builtIns := []Role{
		{Name: RoleSuperadmin, DisplayName: "超级管理员", Description: "拥有全部菜单与管理接口权限", MenuPaths: all, IsBuiltIn: true, IsSuperadmin: true},
		{Name: RoleAdmin, DisplayName: "管理员", Description: "拥有全部菜单与管理接口权限", MenuPaths: all, IsBuiltIn: true, IsSuperadmin: true},
		{Name: RoleUser, DisplayName: "普通用户", Description: "可查看资产与漏洞、创建扫描任务", MenuPaths: DefaultUserMenuPaths(), IsBuiltIn: true, IsSuperadmin: false},
	}

	for i := range builtIns {
		r := builtIns[i]
		set := bson.M{
			"is_built_in":   true,
			"is_superadmin": r.IsSuperadmin,
			"update_time":   time.Now(),
		}
		if r.Name == RoleSuperadmin {
			set["menu_paths"] = all
		}
		update := bson.M{
			"$set": set,
			"$setOnInsert": bson.M{
				"name":         r.Name,
				"display_name": r.DisplayName,
				"description":  r.Description,
				"menu_paths":   r.MenuPaths,
				"create_time":  time.Now(),
			},
		}
		if r.Name == RoleSuperadmin {
			delete(update["$setOnInsert"].(bson.M), "menu_paths")
		}
		if _, err := m.coll.UpdateOne(ctx, bson.M{"name": r.Name}, update, options.Update().SetUpsert(true)); err != nil {
			return err
		}

		// 旧版本可能存在缺少 menu_paths 字段的角色文档，补齐默认值避免菜单全空
		if _, err := m.coll.UpdateOne(ctx,
			bson.M{"name": r.Name, "menu_paths": bson.M{"$exists": false}},
			bson.M{"$set": bson.M{"menu_paths": r.MenuPaths}},
		); err != nil {
			return err
		}
	}
	return nil
}

// CountUsersByRole 统计仍在使用指定角色的用户数，用于删除角色前的占用检查
func (m *RoleModel) CountUsersByRole(ctx context.Context, roleName string) (int64, error) {
	users := m.coll.Database().Collection(UserCollection, options.Collection().SetReadPreference(readpref.Primary()))
	return users.CountDocuments(ctx, bson.M{"role": roleName})
}

// 列表与行尾新建共用一行，但分别授权。接口权限和角色菜单使用相同的路径。
const (
	MenuTask           = "/task"
	MenuTaskCreate     = "/task/create"
	MenuCronTask       = "/cron-task"
	MenuCronTaskCreate = "/cron-task/create"
	MenuScanTemplate   = "/task/template"
)

// MenuPathList 和普通用户共用基础菜单。扩展菜单只进入可配置清单。
func MenuPathList() []string {
	return append(DefaultUserMenuPaths(),
		"/space-engine/online-search",
		"/space-engine/api-config",
		"/space-engine/cron-task",
		"/settings-subfinder",
		"/poc",
		"/fingerprint",
		"/blacklist",
		"/proxy-pool",
		"/ai-config",
		"/settings-mcp",
		"/worker",
		"/worker-logs",
		"/settings-notify",
		"/high-risk-filter",
		"/user",
		"/registration-config",
		"/organization",
		"/settings-branding",
		"/settings-role",
	)
}

// DefaultUserMenuPaths 仅用于内置 user 的初始授权。列表、新建、详情和编辑均独立授权。
func DefaultUserMenuPaths() []string {
	return []string{
		"/dashboard",
		"/asset-management/space-search",
		MenuTask, MenuTaskCreate,
		MenuCronTask, MenuCronTaskCreate,
		MenuScanTemplate,
		"/report",
		// 需要具体记录的子页不作为菜单入口。
		"/task/detail",
		"/task/edit/:id",
		"/cron-task/edit/:id",
	}
}

// AssignableMenuPaths mirrors the console's role editor. Delegated
// administrators cannot receive the built-in-only management menu.
func AssignableMenuPaths(roleName string, isAdmin bool, paths []string) []string {
	builtinAdmin := roleName == RoleAdmin || roleName == RoleSuperadmin
	result := make([]string, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		// 兼容旧角色已经授予的出口代理菜单，不给未授权的角色增加权限。
		if path == "/settings-proxy" {
			path = "/proxy-pool"
		}
		if seen[path] || !IsValidMenuPath(path) {
			continue
		}
		switch path {
		case "/settings-mcp":
			if !builtinAdmin {
				continue
			}
		case "/ai-config", "/user", "/registration-config", "/organization", "/settings-branding",
			"/settings-role", "/settings-notify", "/proxy-pool", "/worker", "/worker-logs":
			if !builtinAdmin && (!isAdmin || roleName == RoleUser) {
				continue
			}
		}
		seen[path] = true
		result = append(result, path)
	}
	return result
}

// IsValidMenuPath 校验菜单路径是否在系统可配置范围内
func IsValidMenuPath(path string) bool {
	for _, p := range MenuPathList() {
		if p == path {
			return true
		}
	}
	return false
}
