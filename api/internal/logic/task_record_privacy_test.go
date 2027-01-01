package logic

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func captureRecordDiagnostics(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	old := logx.Reset()
	t.Cleanup(func() { logx.SetWriter(old) })
	logx.SetWriter(logx.NewWriter(&logs))
	return &logs
}

func TestDraftDiagnosticPrivacyMongo(t *testing.T) {
	ctx, s, org, _ := newTaskCreateFixture(t)
	logs := captureRecordDiagnostics(t)
	req := &types.MainTaskCreateReq{
		SaveAsDraft: true, Name: "private-draft-name", Target: "fixture.invalid",
		OrgId: org.Id.Hex(), Config: draftScanConfig, Workers: []string{"private-worker"},
	}
	created, err := NewMainTaskCreateLogic(ctx, s).MainTaskCreate(req)
	require.NoError(t, err)
	require.Zero(t, created.Code)
	task, err := s.GetMainTaskModel().FindById(ctx, created.Id)
	require.NoError(t, err)
	require.NotNil(t, task)
	for _, field := range []string{req.Name, req.Target, req.OrgId, req.Workers[0]} {
		require.Contains(t, task.Config, field)
		require.False(t, strings.Contains(logs.String(), field), "draft field logged")
	}
	edited, err := NewMainTaskUpdateLogic(ctx, s).MainTaskUpdate(&types.MainTaskUpdateReq{
		Id: created.Id, Name: "renamed", DraftRevision: &task.DraftRevision,
	})
	require.NoError(t, err)
	require.Zero(t, edited.Code)
	require.False(t, strings.Contains(logs.String(), created.Id), "draft ID logged")
}

func TestTaskRecordErrorPrivacy(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, op := range []string{"detail", "edit", "archive preflight", "archive write"} {
		mt.Run(op, func(mt *mtest.T) {
			s := &svc.ServiceContext{MongoDB: mt.DB}
			mt.AddMockResponses(mtest.CreateSuccessResponse())
			s.GetMainTaskModel()
			mt.ClearMockResponses()
			mt.ClearEvents()
			const diagnostic = "private-storage-value"
			mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: diagnostic}))
			logs := captureRecordDiagnostics(mt.T)
			ctx := context.WithValue(mt.Context(), middleware.UserIdKey, "private-actor")
			id := primitive.NewObjectID().Hex()
			var code int
			var msg string
			switch op {
			case "detail":
				result, err := NewMainTaskDetailLogic(ctx, s).MainTaskDetail(&types.MainTaskDetailReq{Id: id})
				require.NoError(mt, err)
				code, msg = result.Code, result.Msg
			case "edit":
				result, err := NewMainTaskUpdateLogic(ctx, s).MainTaskUpdate(&types.MainTaskUpdateReq{Id: id, DraftRevision: new(int64)})
				require.NoError(mt, err)
				code, msg = result.Code, result.Msg
			default:
				ids := []string{id}
				if op == "archive preflight" {
					ids = append(ids, primitive.NewObjectID().Hex())
				}
				result := SetTaskArchive(ctx, s, ids, true)
				code, msg = result.Code, result.Msg
			}
			require.Equal(mt, 500, code)
			require.Len(mt, mt.GetAllStartedEvents(), 1)
			require.NotEmpty(mt, logs.String())
			for _, value := range []string{diagnostic, id, "private-actor"} {
				require.False(mt, strings.Contains(msg+logs.String(), value), "diagnostic contains private data")
			}
		})
	}
}
