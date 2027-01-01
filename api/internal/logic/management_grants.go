package logic

import (
	"context"
	"errors"
	"slices"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

func managementDenied() *types.BaseResp {
	return &types.BaseResp{Code: 403, Msg: "当前管理权限不允许修改该账号或授予这些权限"}
}

func managementUnavailable() *types.BaseResp {
	return &types.BaseResp{Code: 503, Msg: "暂时无法确认管理权限，请重试"}
}

// ConsoleAccess checks entry to the management page. A write must also
// respect the current administrator's authority over the affected identities.
func managementRole(ctx context.Context, s *svc.ServiceContext, menu string) (*model.Role, *types.BaseResp) {
	name := middleware.GetRole(ctx)
	if s == nil || !validAccountID(middleware.GetUserId(ctx)) || middleware.GetTokenId(ctx) != "" {
		return nil, managementDenied()
	}
	manager, err := s.ConsoleRole(ctx, name)
	if err != nil {
		return nil, managementUnavailable()
	}
	if manager == nil || manager.Name != name || (!manager.IsSuperadmin && name != model.RoleAdmin) ||
		!slices.Contains(manager.MenuPaths, menu) {
		return nil, managementDenied()
	}
	return manager, nil
}

// Only the recovery administrator may control a superadmin identity. Only
// built-in administrators may manage other administrators or delegate that flag.
func withinManagementGrant(manager, role *model.Role) bool {
	if manager == nil || role == nil {
		return false
	}
	if manager.Name == model.RoleSuperadmin {
		return true
	}
	if (manager.Name != model.RoleAdmin && !manager.IsSuperadmin) || role.Name == model.RoleSuperadmin ||
		(manager.Name != model.RoleAdmin && (role.Name == model.RoleAdmin || role.IsSuperadmin)) {
		return false
	}
	for _, path := range model.AssignableMenuPaths(role.Name, role.IsSuperadmin, role.MenuPaths) {
		if !slices.Contains(manager.MenuPaths, path) {
			return false
		}
	}
	return true
}

// Check both the current and proposed role. A caller must not bypass
// protection by downgrading the target as part of the same edit.
func accountChangeDenied(ctx context.Context, s *svc.ServiceContext, target *model.User, assign string) *types.BaseResp {
	_, refusal := checkAccountChange(ctx, s, target, assign)
	return refusal
}

// Return the actual role that was checked, so an intervening replacement
// under the same name cannot silently change the authority being assigned.
func checkAccountChange(ctx context.Context, s *svc.ServiceContext, target *model.User, assign string) (*model.Role, *types.BaseResp) {
	if assign == model.RoleSuperadmin && (target == nil || target.Role != assign) {
		return nil, &types.BaseResp{Code: 400, Msg: "该角色不可分配"}
	}
	manager, refusal := managementRole(ctx, s, "/user")
	if refusal != nil {
		return nil, refusal
	}
	if target != nil && manager.Name != model.RoleSuperadmin {
		current, err := s.ConsoleRole(ctx, target.EffectiveRole())
		if err != nil {
			return nil, managementUnavailable()
		}
		if !withinManagementGrant(manager, current) {
			return nil, managementDenied()
		}
	}
	if assign == "" || (target != nil && target.EffectiveRole() == assign) {
		return nil, nil
	}
	if manager.Name == model.RoleSuperadmin && (assign == model.RoleUser || assign == model.RoleAdmin) {
		return nil, nil
	}
	next, err := s.RoleForAssignment(ctx, assign)
	if err != nil {
		return nil, managementUnavailable()
	}
	if next == nil {
		return nil, &types.BaseResp{Code: 400, Msg: "角色不存在或不可分配"}
	}
	if !withinManagementGrant(manager, next) {
		return nil, managementDenied()
	}
	return next, nil
}

func writeAssignedAccount(ctx context.Context, roles *model.RoleModel, next *model.Role, userID primitive.ObjectID, write func() error) error {
	if next == nil || builtInRoleName(next.Name) || next.IsBuiltIn {
		return write()
	}
	if err := roles.EnsureUniqueName(ctx); err != nil {
		return err
	}
	id, err := roles.ReserveAssignment(ctx, next, userID)
	if err != nil {
		return err
	}
	err = write()
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) && !mongo.IsDuplicateKeyError(err) {
		// The account write may still commit. Keep the reservation for
		// reconciliation instead of guessing from a timeout or connection loss.
		logx.Errorf("[Role] account assignment outcome unknown: %T", err)
		return err
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if releaseErr := roles.FinishAssignment(cleanup, next, id); releaseErr != nil {
		logx.Errorf("[Role] assignment cleanup failed: %T", releaseErr)
	}
	return err
}

func roleChangeDenied(ctx context.Context, s *svc.ServiceContext, before, after *model.Role) *types.BaseResp {
	manager, refusal := managementRole(ctx, s, "/settings-role")
	if refusal != nil {
		return refusal
	}
	for _, role := range []*model.Role{before, after} {
		if role != nil && !withinManagementGrant(manager, role) {
			return managementDenied()
		}
	}
	return nil
}
