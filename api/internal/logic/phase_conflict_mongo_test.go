package logic

import (
	"encoding/json"
	"fmt"
	"testing"

	"cscan/api/internal/svc"
	"cscan/internal/model"
	"cscan/internal/scheduler"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// Only synthetic receipts. No workers, targets, or notification clients.
func TestPhaseConflictMongo(t *testing.T) {
	ctx, db := disposableReportDatabase(t)
	cache := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: cache.Addr(), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	s := &svc.ServiceContext{MongoDB: db, Scheduler: scheduler.NewScheduler(client)}
	tasks := model.NewMainTaskModel(db)
	for _, prior := range []int{0, 1, 2} {
		t.Run(fmt.Sprintf("prior-%d", prior), func(t *testing.T) {
			oid := primitive.NewObjectID()
			id := oid.Hex()
			child := id + "-1"
			_, err := db.Collection("maintask").InsertOne(ctx, bson.M{
				"_id": oid, "task_id": id, "dispatch_generation": "current",
				"status": model.TaskStatusStarted, "sub_task_count": 4,
				"scan_summary": bson.M{"warning_codes": bson.A{"existing"}},
			})
			require.NoError(t, err)
			_, err = cache.SAdd("cscan:task:processing", child)
			require.NoError(t, err)
			lease := func(owner, generation string) {
				t.Helper()
				info, err := json.Marshal(scheduler.TaskInfo{TaskId: child, MainTaskId: id, DispatchGeneration: generation})
				require.NoError(t, err)
				require.NoError(t, cache.Set("cscan:task:info:"+child, string(info)))
				execution, err := json.Marshal(map[string]any{
					"taskId": child, "leaseToken": owner, "dispatchGeneration": generation,
					"taskProtocol": 1, "instanceId": owner, "workerName": owner,
				})
				require.NoError(t, err)
				require.NoError(t, cache.Set("cscan:task:execution:"+child, string(execution)))
			}
			read := func() *model.MainTask {
				t.Helper()
				task, err := tasks.FindById(ctx, id)
				require.NoError(t, err)
				require.NotNil(t, task)
				return task
			}
			receipt := func(owner, phase string, count, assets int) error {
				result := &model.TaskPhaseSummary{Phase: phase, Status: model.TaskPhaseComplete, Assets: assets}
				_, err := s.IncrSubTaskDone(ctx, child, id, owner, phase, false, count, result, nil)
				return err
			}
			lease("A", "current")
			for i := 0; i < prior; i++ {
				name := []string{"alpha", "beta"}[i]
				require.NoError(t, receipt("A", name, i+1, 7))
				require.NoError(t, receipt("A", name, 9, 99))
			}
			before := read()
			require.Equal(t, prior*(prior+1)/2, before.SubTaskDone)
			require.Equal(t, before.SubTaskDone, before.ScanSummary.PhaseCount)
			for _, phase := range before.ScanSummary.Phases {
				require.Equal(t, 7, phase.Assets)
			}
			lease("B", "expired")
			require.ErrorIs(t, receipt("B", "alpha", 1, 99), scheduler.ErrTaskLeaseConflict)
			lease("B", "current")
			require.ErrorIs(t, receipt("A", "alpha", 1, 99), scheduler.ErrTaskLeaseConflict)
			require.Equal(t, before, read())
			if prior == 0 {
				require.NoError(t, receipt("B", "alpha", 1, 7))
				require.NoError(t, receipt("B", "beta", 2, 7))
				_, err := s.IncrSubTaskDone(ctx, child, id, "B", "complete", true, 1,
					&model.TaskPhaseSummary{Phase: "complete", Status: model.TaskPhaseComplete}, nil)
				require.NoError(t, err)
				got := read()
				require.Equal(t, model.TaskStatusSuccess, got.Status)
				require.Equal(t, 4, got.SubTaskDone)
				require.Equal(t, 4, got.ScanSummary.PhaseCount)
				return
			}
			require.ErrorIs(t, receipt("B", "alpha", 2, 99), scheduler.ErrTaskLeaseConflict)
			got := read()
			require.Equal(t, model.TaskStatusFailure, got.Status)
			require.NotNil(t, got.EndTime)
			require.Contains(t, got.Result, "租约冲突")
			require.False(t, got.ScanSummary.Complete)
			require.Equal(t, model.TaskStatusFailure, got.ScanSummary.Outcome)
			require.Equal(t, model.VulnerabilityConclusionNotEvaluated, got.ScanSummary.VulnerabilityConclusion)
			require.ElementsMatch(t, []string{"existing", "phase_lease_conflict"}, got.ScanSummary.WarningCodes)
			require.Equal(t, before.ScanSummary.Phases, got.ScanSummary.Phases)
			require.Equal(t, before.ScanSummary.PhaseCount, got.ScanSummary.PhaseCount)
			require.Equal(t, before.SubTaskDone, got.SubTaskDone)
			require.Equal(t, before.Progress, got.Progress)
			require.ErrorIs(t, receipt("B", "alpha", 2, 99), scheduler.ErrTaskLeaseConflict)
			require.Equal(t, got, read())
		})
	}
}
