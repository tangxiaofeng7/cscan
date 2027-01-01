package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestConcurrentReceiptCountsMongo(t *testing.T) {
	const writers = 12
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	m := NewMainTaskModel(db)
	for _, tc := range []struct {
		name                                 string
		start, total, delta, want, uniqueIDs int
	}{
		{"duplicate", 0, 4, 1, 1, 1},
		// Different receipts must be retained even when only one increment
		// fits. Replaying the same key alone would only test deduplication.
		{"last slot", 1, 2, 1, 2, writers},
		{"oversized batch", 1, 2, 2, 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := primitive.NewObjectID()
			_, err := m.coll.InsertOne(ctx, bson.M{
				"_id": id, "task_id": id.Hex(), "status": TaskStatusStarted, "dispatch_generation": "current",
				"sub_task_count": tc.total, "sub_task_done": tc.start,
			})
			require.NoError(t, err)
			children := make([]string, tc.uniqueIDs)
			for i := range children {
				children[i] = primitive.NewObjectID().Hex()
			}
			type result struct {
				row      *MainTask
				inserted bool
				err      error
			}
			results := make(chan result, writers)
			start := make(chan struct{})
			for i := range cap(results) {
				report := phase(children[i%len(children)], "alpha", TaskPhaseComplete, 1)
				report.LeaseGeneration = "fixture"
				key := TaskPhaseReportKey(report.SubTaskId, report.Phase)
				go func() {
					<-start
					row, inserted, err := m.RecordLeasedPhaseSummaryForDispatch(ctx, id.Hex(), "current", key, report, tc.delta)
					results <- result{row, inserted, err}
				}()
			}
			close(start)
			// Join all writers before an assertion can end this test.
			all := make([]result, cap(results))
			for i := range all {
				all[i] = <-results
			}
			inserts := 0
			for _, got := range all {
				require.NoError(t, got.err)
				require.NotNil(t, got.row)
				require.Equal(t, tc.want, got.row.SubTaskDone)
				if got.inserted {
					inserts++
				}
			}
			require.Equal(t, tc.uniqueIDs, inserts)
			stored, err := m.FindById(ctx, id.Hex())
			require.NoError(t, err)
			require.Equal(t, tc.want, stored.SubTaskDone)
			require.Len(t, stored.ScanSummary.Phases, tc.uniqueIDs)
			for _, child := range children {
				require.Equal(t, child, stored.ScanSummary.Phases[TaskPhaseReportKey(child, "alpha")].SubTaskId)
			}
		})
	}
}

func TestPhaseConflictFencesMongo(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	m := NewMainTaskModel(db)
	report := phase("child", "alpha", TaskPhaseComplete, 1)
	report.LeaseGeneration = "second"
	key := TaskPhaseReportKey(report.SubTaskId, report.Phase)
	receipt := func(id string, p TaskPhaseSummary) error {
		_, _, err := m.RecordLeasedPhaseSummaryForDispatch(ctx, id, "g", key, p, 1)
		return err
	}
	t.Run("missing parent", func(t *testing.T) {
		require.ErrorIs(t, receipt(primitive.NewObjectID().Hex(), report), ErrTaskDispatchConflict)
	})
	for _, tc := range []struct {
		name, status string
		archived     bool
		change       func(*TaskPhaseSummary)
	}{
		{"paused", TaskStatusPaused, false, nil},
		{"stopped", TaskStatusStopped, false, nil},
		{"terminal", TaskStatusPartial, false, nil},
		{"archive", TaskStatusStarted, true, nil},
		{"wrong child", TaskStatusStarted, false, func(p *TaskPhaseSummary) { p.SubTaskId = "other" }},
		{"wrong phase", TaskStatusStarted, false, func(p *TaskPhaseSummary) { p.Phase = "other" }},
		{"no prior identity", TaskStatusStarted, false, func(p *TaskPhaseSummary) { p.LeaseGeneration = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oid := primitive.NewObjectID()
			first := report
			first.LeaseGeneration = "first"
			if tc.change != nil {
				tc.change(&first)
			}
			_, err := m.coll.InsertOne(ctx, bson.M{
				"_id": oid, "task_id": oid.Hex(), "status": tc.status, "archived": tc.archived,
				"dispatch_generation": "g", "scan_summary": bson.M{"phases": bson.M{key: first}},
			})
			require.NoError(t, err)
			raw := func() bson.Raw {
				doc, err := m.coll.FindOne(ctx, bson.M{"_id": oid}).Raw()
				require.NoError(t, err)
				return doc
			}
			before := raw()
			require.ErrorIs(t, receipt(oid.Hex(), report), ErrTaskDispatchConflict)
			require.Equal(t, before, raw())
		})
	}
	t.Run("concurrent conflicts preserve sibling", func(t *testing.T) {
		oid := primitive.NewObjectID()
		first := report
		first.LeaseGeneration = "first"
		sibling := phase("sibling", "beta", TaskPhaseComplete, 1)
		sibling.Vulnerabilities = 3
		phases := map[string]TaskPhaseSummary{key: first, TaskPhaseReportKey("sibling", "beta"): sibling}
		_, err := m.coll.InsertOne(ctx, bson.M{
			"_id": oid, "task_id": oid.Hex(), "status": TaskStatusPending, "dispatch_generation": "g",
			"scan_summary": bson.M{"phases": phases, "phase_count": 2}, "sub_task_count": 4, "sub_task_done": 2,
		})
		require.NoError(t, err)
		results := make(chan error, 8)
		for range cap(results) {
			go func() { results <- receipt(oid.Hex(), report) }()
		}
		for range cap(results) {
			require.ErrorIs(t, <-results, ErrTaskDispatchConflict)
		}
		got, err := m.FindById(ctx, oid.Hex())
		require.NoError(t, err)
		require.Equal(t, TaskStatusFailure, got.Status)
		require.Equal(t, []string{"phase_lease_conflict"}, got.ScanSummary.WarningCodes)
		require.Equal(t, VulnerabilityConclusionFindings, got.ScanSummary.VulnerabilityConclusion)
		require.Equal(t, phases, got.ScanSummary.Phases)
		require.Equal(t, 2, got.SubTaskDone)
	})
}
