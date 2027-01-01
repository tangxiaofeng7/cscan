package model

import (
	"context"
	"testing"
	"time"

	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestVul_ReverifyManualFix(t *testing.T) {
	m := NewVulModel(testdb.Open(t))
	ctx := t.Context()
	record := &Vul{Status: VulStatusOpen}
	require.NoError(t, m.Insert(ctx, record))
	id := record.Id.Hex()
	changed, err := m.RecordDisposition(ctx, []string{id}, VulStatusFixed, RiskDisposition{Actor: "test"}, time.Now())
	require.NoError(t, err)
	require.EqualValues(t, 1, changed)
	read := func() *Vul {
		t.Helper()
		doc, err := m.FindById(ctx, id)
		require.NoError(t, err)
		require.NotNil(t, doc)
		return doc
	}

	fixed := read()
	require.NoError(t, m.MarkReverifyStarted(ctx, fixed, "uncertain", "test"))
	require.NoError(t, m.ApplyReverifyResult(ctx, id, &VulReverifyResult{
		TaskID: "uncertain", Conclusion: ReverifyConclusionInconclusive,
	}))
	pending := read()
	require.True(t, pending.VerifyPending)
	require.Equal(t, VulStatusFixed, pending.Status)
	require.Equal(t, VulFixSourceManual, pending.FixConfirmSource)
	require.Equal(t, fixed.FixedAt, pending.FixedAt)
	require.Equal(t, fixed.Disposition, pending.Disposition)
	require.Equal(t, fixed.ResolutionEvents, pending.ResolutionEvents)

	require.NoError(t, m.MarkReverifyStarted(ctx, pending, "confirmed", "test"))
	require.NoError(t, m.ApplyReverifyResult(ctx, id, &VulReverifyResult{
		TaskID: "confirmed", Conclusion: ReverifyConclusionStillVuln,
		Evidence: &TaskPhaseSummary{
			Phase: "poc", Status: TaskPhaseComplete,
			Coverage:                TaskPhaseCoverage{Input: 1, Attempted: 1, Succeeded: 1},
			VulnerabilityConclusion: VulnerabilityConclusionFindings, Vulnerabilities: 1,
		},
	}))
	reopened := read()
	require.Equal(t, ReverifyStatusDone, reopened.ReverifyStatus)
	require.Equal(t, ReverifyConclusionStillVuln, reopened.ReverifyConclusion)
	require.False(t, reopened.VerifyPending)
	require.Equal(t, VulStatusOpen, reopened.Status)
	require.True(t, reopened.FixedAt.IsZero())
	require.Empty(t, reopened.FixConfirmSource)
	require.Nil(t, reopened.Disposition)
	require.Len(t, reopened.ResolutionEvents, 2)
	require.Equal(t, VulStatusOpen, reopened.ResolutionEvents[1].Status)
}

// A reverify task that ends without a worker report must not leave its vulnerabilities
// in reverifying forever; only the reverifying rows bound to that task are touched.
func TestVul_FailPendingReverifyByTask(t *testing.T) {
	m := NewVulModel(testdb.Open(t))
	ctx := context.Background()

	_, err := m.coll.InsertMany(ctx, []interface{}{
		bson.M{"reverify_task_id": "task-a", "reverify_status": ReverifyStatusReverifying, "url": "https://a"},
		bson.M{"reverify_task_id": "task-a", "reverify_status": ReverifyStatusReverifying, "url": "https://b"},
		bson.M{"reverify_task_id": "task-b", "reverify_status": ReverifyStatusReverifying, "url": "https://c"},
		bson.M{"reverify_task_id": "task-a", "reverify_status": ReverifyStatusDone, "url": "https://d"},
	})
	require.NoError(t, err)

	changed, err := m.FailPendingReverifyByTask(ctx, "task-a")
	require.NoError(t, err)
	require.Equal(t, int64(2), changed)

	count, err := m.coll.CountDocuments(ctx, bson.M{
		"reverify_task_id": "task-a", "reverify_status": ReverifyStatusFailed,
		"reverify_conclusion": ReverifyConclusionInconclusive, "verify_pending": true,
	})
	require.NoError(t, err)
	require.Equal(t, int64(2), count)

	for taskID, status := range map[string]string{"task-b": ReverifyStatusReverifying, "task-a": ReverifyStatusDone} {
		filter := bson.M{"reverify_task_id": taskID, "reverify_status": status}
		if status == ReverifyStatusDone {
			filter["url"] = "https://d"
		}
		untouched, err := m.coll.CountDocuments(ctx, filter)
		require.NoError(t, err)
		require.Equal(t, int64(1), untouched, "%s/%s", taskID, status)
	}
}
