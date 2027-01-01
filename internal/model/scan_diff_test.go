package model

import (
	"context"
	"testing"
	"time"

	"cscan/pkg/testdb"

	"go.mongodb.org/mongo-driver/bson"
)

func TestScanDiffDatabaseIsolation(t *testing.T) {
	first := NewScanDiffModel(testdb.Open(t))
	second := NewScanDiffModel(testdb.Open(t))
	if first.coll.Database().Name() == second.coll.Database().Name() {
		t.Fatal("independent tests must not drop the same database")
	}
}

func TestScanDiff_DeleteOlderThan(t *testing.T) {
	m := NewScanDiffModel(testdb.Open(t))

	ctx := context.Background()
	now := time.Now()
	old := now.Add(-100 * 24 * time.Hour)

	docs := []ScanDiff{
		{TaskId: "t1", DiffType: ScanDiffTypeAsset, ChangeType: ScanDiffChangeAdded, TargetKey: "a.example.com:80", CreateTime: old},
		{TaskId: "t1", DiffType: ScanDiffTypeAsset, ChangeType: ScanDiffChangeAdded, TargetKey: "b.example.com:80", CreateTime: now},
		{TaskId: "t1", DiffType: ScanDiffTypeVul, ChangeType: ScanDiffChangeAdded, TargetKey: "c.example.com:443:x", CreateTime: old},
	}
	if err := m.BatchInsert(ctx, docs); err != nil {
		t.Fatalf("BatchInsert failed: %v", err)
	}

	// 保留期 90 天：old 的 2 条应被清理，now 的 1 条保留
	deleted, err := m.DeleteOlderThan(ctx, now.Add(-ScanDiffRetentionDays*24*time.Hour))
	if err != nil {
		t.Fatalf("DeleteOlderThan failed: %v", err)
	}
	if deleted != 2 {
		t.Errorf("expected 2 deleted, got %d", deleted)
	}

	remaining, err := m.coll.CountDocuments(ctx, bson.M{})
	if err != nil {
		t.Fatalf("count remaining failed: %v", err)
	}
	if remaining != 1 {
		t.Errorf("expected 1 remaining, got %d", remaining)
	}
}

func TestScanDiff_BatchInsert_And_Count(t *testing.T) {
	m := NewScanDiffModel(testdb.Open(t))

	ctx := context.Background()
	docs := []ScanDiff{
		{TaskId: "t2", DiffType: ScanDiffTypeAsset, ChangeType: ScanDiffChangeAdded, TargetKey: "x.example.com:80"},
		{TaskId: "t2", DiffType: ScanDiffTypeAsset, ChangeType: ScanDiffChangeUpdated, TargetKey: "y.example.com:80", Changes: []FieldChange{{Field: "title", OldValue: "a", NewValue: "b"}}},
	}
	if err := m.BatchInsert(ctx, docs); err != nil {
		t.Fatalf("BatchInsert failed: %v", err)
	}

	added, err := m.CountByTaskIdAndType(ctx, "t2", ScanDiffTypeAsset, ScanDiffChangeAdded)
	if err != nil {
		t.Fatalf("count failed: %v", err)
	}
	if added != 1 {
		t.Errorf("expected 1 added, got %d", added)
	}

	stat, err := m.Stat(ctx, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("stat failed: %v", err)
	}
	total := int64(0)
	for _, s := range stat {
		total += s.Count
	}
	if total != 2 {
		t.Errorf("expected stat total 2, got %d", total)
	}
}
