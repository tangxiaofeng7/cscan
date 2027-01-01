package logic

import (
	"context"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/testdb"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

// Retrying copies and starts a new task. Queued or running tasks must not be
// duplicated; terminal outcomes and never-started tasks may be retried.
func TestCanRetryTask(t *testing.T) {
	for status, want := range map[string]bool{
		model.TaskStatusCreated:         true,
		model.TaskStatusPending:         false,
		model.TaskStatusStarted:         false,
		model.TaskStatusPaused:          true,
		model.TaskStatusSuccess:         true,
		model.TaskStatusPartial:         true,
		model.TaskStatusFailure:         true,
		model.TaskStatusStopped:         true,
		model.TaskStatusRevoked:         true,
		model.TaskStatusLegacyCompleted: true,
		"":                              false,
		"unknown":                       false,
	} {
		if got := canRetryTask(status); got != want {
			t.Errorf("canRetryTask(%q) = %v, want %v", status, got, want)
		}
	}
}

func TestMainTaskRetryRejectsRunningTask(t *testing.T) {
	db := testdb.Open(t)
	// Insert forces CREATED (the never-started default), so the status is set afterwards.
	for _, status := range []string{model.TaskStatusStarted, model.TaskStatusPending} {
		t.Run(status, func(t *testing.T) {
			ctx := context.WithValue(t.Context(), middleware.UserIdKey, "synthetic")
			s := &svc.ServiceContext{MongoDB: db}
			running := &model.MainTask{
				TaskId: "run-" + status, Name: "running", Target: "192.0.2.1", Config: `{"domainScan":{"subfinder":true}}`,
			}
			require.NoError(t, s.GetMainTaskModel().Insert(ctx, running))
			require.NoError(t, s.GetMainTaskModel().Update(ctx, running.Id.Hex(), bson.M{"status": status}))

			resp, err := NewMainTaskRetryLogic(ctx, s).MainTaskRetry(&types.MainTaskRetryReq{Id: running.Id.Hex()})
			require.NoError(t, err)
			require.Equal(t, xerr.TaskStatusError, resp.Code)
			require.Empty(t, resp.Id)
			require.Contains(t, resp.Msg, status)

			total, err := s.GetMainTaskModel().Count(ctx, bson.M{"task_id": running.TaskId})
			require.NoError(t, err)
			require.Equal(t, int64(1), total, "a rejected retry must not create a copy")
		})
	}
}
