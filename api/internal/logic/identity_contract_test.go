package logic

import (
	"context"
	"fmt"
	"testing"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
)

func TestFirstAccountAndRegistrationApproval(t *testing.T) {
	for _, decision := range []string{model.StatusEnable, model.StatusDisable} {
		t.Run(decision, func(t *testing.T) {
			s := newTestSvcCtxDB(t)
			s.UserModel = model.NewUserModel(s.MongoDB)
			ctx := t.Context()
			register := NewUserRegisterLogic(ctx, s)
			const password = "ExampleOnly123!"
			// Only the public bootstrap endpoint can create the first owner.
			denied, err := NewUserCreateLogic(ctx, s).UserCreate(&types.UserCreateReq{
				Username: "owner", Password: password, Status: model.StatusEnable,
			})
			require.NoError(t, err)
			require.Equal(t, 403, denied.Code)
			firstStart := time.Now().Truncate(time.Millisecond)
			first, err := register.Register(&types.RegisterReq{Username: "owner", Password: password})
			require.NoError(t, err)
			require.Zero(t, first.Code)
			owner, valid, err := s.UserModel.VerifyPassword(ctx, "owner", password)
			require.NoError(t, err)
			require.True(t, valid)
			require.Equal(t, model.RoleSuperadmin, owner.Role)
			require.WithinRange(t, owner.CreateTime, firstStart, time.Now())
			require.Equal(t, owner.CreateTime, owner.UpdateTime)

			req := &types.RegisterReq{Username: "member", Password: password}
			_, err = register.Register(req)
			require.Error(t, err)
			member, err := s.UserModel.FindByUsername(ctx, req.Username)
			require.NoError(t, err)
			require.Nil(t, member)

			configStart := time.Now().Truncate(time.Second)
			saved, err := NewRegistrationConfigSaveLogic(ctx, s).Save(&types.RegistrationConfigSaveReq{
				Enabled: true, RequireApproval: true, Revision: settingAbsent,
			})
			require.NoError(t, err)
			require.Zero(t, saved.Code)
			persisted, configured, err := loadRegistrationConfig(ctx, s)
			require.NoError(t, err)
			require.True(t, configured)
			require.Equal(t, persisted.UpdateTime, saved.Config.UpdateTime)
			changed, err := time.ParseInLocation(time.DateTime, persisted.UpdateTime, time.Local)
			require.NoError(t, err)
			require.WithinRange(t, changed, configStart, time.Now())

			registeredAt := time.Now().Truncate(time.Millisecond)
			result, err := register.Register(req)
			require.NoError(t, err)
			require.Zero(t, result.Code)
			member, err = s.UserModel.FindByUsername(ctx, req.Username)
			require.NoError(t, err)
			require.NotNil(t, member)
			require.Equal(t, model.RoleUser, member.Role)
			require.Equal(t, "pending", member.Status)
			require.WithinRange(t, member.CreateTime, registeredAt, time.Now())
			require.Equal(t, member.CreateTime, member.UpdateTime)
			_, valid, err = s.UserModel.VerifyPassword(ctx, req.Username, password)
			require.NoError(t, err)
			require.False(t, valid, "pending users must not authenticate")

			admin := context.WithValue(ctx, middleware.UserIdKey, owner.Id.Hex())
			admin = context.WithValue(admin, middleware.RoleKey, owner.Role)
			approval := NewUserApproveLogic(admin, s)
			reviewedAt := time.Now().Truncate(time.Millisecond)
			approved, err := approval.Approve(&types.UserApproveReq{Id: member.Id.Hex(), Status: decision})
			require.NoError(t, err)
			require.Zero(t, approved.Code)
			reviewed, err := s.UserModel.FindByUsername(ctx, req.Username)
			require.NoError(t, err)
			require.NotNil(t, reviewed)
			require.Equal(t, decision, reviewed.Status)
			require.Equal(t, member.CreateTime, reviewed.CreateTime)
			require.WithinRange(t, reviewed.UpdateTime, reviewedAt, time.Now())
			_, err = approval.Approve(&types.UserApproveReq{Id: member.Id.Hex(), Status: model.StatusEnable})
			require.Error(t, err, "only pending users may be reviewed")
		})
	}
}

func TestTaskLogRoleAndOwnership(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	s.RoleModel = model.NewRoleModel(s.MongoDB)
	require.NoError(t, s.RoleModel.Insert(ctx, &model.Role{Name: "supervisor", IsSuperadmin: true}))
	require.NoError(t, s.RoleModel.Insert(ctx, &model.Role{Name: "viewer"}))
	s.WorkerLogReader = svc.NewWorkerLogReader(s.MongoDB)
	task := &model.MainTask{TaskId: "task-local", CreatedBy: "owner"}
	require.NoError(t, s.GetMainTaskModel().Insert(ctx, task))
	require.NoError(t, model.NewWorkerLogModel(s.MongoDB).InsertMany(ctx, []any{
		model.WorkerLog{TaskId: task.TaskId, Msg: "visible entry", CreateTime: time.Now()},
		model.WorkerLog{TaskId: "other", Msg: "unrelated", CreateTime: time.Now()},
	}))
	for _, tc := range []struct {
		user, role string
		wantCode   int
	}{
		{"member", "supervisor", 0},
		{"member", model.RoleAdmin, 0},
		{"owner", "viewer", 0},
		{"member", "viewer", 403},
		{"member", "unknown", 403},
	} {
		t.Run(tc.user+"-"+tc.role, func(t *testing.T) {
			request := context.WithValue(ctx, middleware.UserIdKey, tc.user)
			request = context.WithValue(request, middleware.RoleKey, tc.role)
			resp, err := NewGetTaskLogsLogic(request, s).GetTaskLogs(&types.GetTaskLogsReq{TaskId: task.TaskId})
			require.NoError(t, err)
			require.Equal(t, tc.wantCode, resp.Code)
			if tc.wantCode == 0 {
				require.Len(t, resp.List, 1)
				require.Equal(t, "visible entry", resp.List[0].Message)
			} else {
				require.Empty(t, resp.List)
			}
		})
	}
}

type taskLogAudit struct {
	logx.Logger
	entries []string
}

func (l *taskLogAudit) Infof(format string, args ...any) {
	l.entries = append(l.entries, fmt.Sprintf(format, args...))
}

func (l *taskLogAudit) Errorf(format string, args ...any) {
	l.entries = append(l.entries, fmt.Sprintf(format, args...))
}

func TestTaskLogPrivacy(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	s.RoleModel = model.NewRoleModel(s.MongoDB)
	s.WorkerLogReader = svc.NewWorkerLogReader(s.MongoDB)
	const legacy, invalid = "private-legacy", "private-invalid"
	for _, id := range []string{legacy, invalid} {
		require.NoError(t, s.GetMainTaskModel().Insert(ctx, &model.MainTask{TaskId: id}))
	}
	require.NoError(t, model.NewWorkerLogModel(s.MongoDB).InsertMany(ctx, []any{
		model.WorkerLog{TaskId: legacy, Msg: "legacy entry", CreateTime: time.Now()},
		map[string]any{"task_id": invalid, "msg": []string{"malformed"}, "create_time": time.Now()},
	}))
	for _, tc := range []struct {
		name, user, role, taskID string
		code                     int
		audit                    string
	}{
		{"missing owner", "member", "viewer", legacy, 403, ""},
		{"both identities empty", "", "viewer", legacy, 403, ""},
		{"admin read", "admin", model.RoleAdmin, legacy, 0, ""},
		{"lookup failure", "admin", model.RoleAdmin, legacy, 500, "[GetTaskLogs] task lookup failed"},
		{"decode failure", "admin", model.RoleAdmin, invalid, 500, "[GetTaskLogs] log read failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			request := context.WithValue(ctx, middleware.UserIdKey, tc.user)
			request = context.WithValue(request, middleware.RoleKey, tc.role)
			if tc.name == "lookup failure" {
				cancelled, cancel := context.WithCancel(request)
				cancel()
				request = cancelled
			}
			reader := NewGetTaskLogsLogic(request, s)
			audit := &taskLogAudit{Logger: reader.Logger}
			reader.Logger = audit
			page, err := reader.GetTaskLogs(&types.GetTaskLogsReq{TaskId: tc.taskID})
			require.NoError(t, err)
			require.Equal(t, tc.code, page.Code)
			if tc.code == 0 {
				require.Len(t, page.List, 1)
				require.Equal(t, "legacy entry", page.List[0].Message)
			} else {
				require.Empty(t, page.List)
				require.Zero(t, page.Total)
			}
			if tc.audit == "" {
				require.Empty(t, audit.entries)
			} else {
				require.Equal(t, []string{tc.audit}, audit.entries)
			}
		})
	}
}
