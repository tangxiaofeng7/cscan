package model

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestLegacyMetadataMergeDoesNotLoseUserFields(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	m := NewAssetTargetMetaModel(db)
	insert := func(value, memo, color string) string {
		t.Helper()
		id := EncodeTargetID(AssetTargetTypeDomain, value)
		require.NoError(t, m.Upsert(ctx, &AssetTargetMeta{
			Id: id, TargetType: "domain", TargetValue: value, Memo: memo, ColorTag: color, Labels: []string{value},
		}))
		return id
	}
	get := func(id string) *AssetTargetMeta {
		t.Helper()
		got, err := m.FindByID(ctx, id)
		require.NoError(t, err)
		return got
	}
	legacy := insert("www.example.org", "kept", "red")
	m.cleanupGhostSubdomainTargets(ctx, "example.org")
	require.NotNil(t, get(legacy), "missing parent")
	parent := insert("example.org", "", "")
	m.cleanupGhostSubdomainTargets(ctx, "example.org")
	require.Nil(t, get(legacy))
	merged := get(parent)
	require.Equal(t, "kept", merged.Memo)
	require.Equal(t, "red", merged.ColorTag)
	require.ElementsMatch(t, []string{"www.example.org", "example.org"}, merged.Labels)
	conflict := insert("second.example.org", "different", "green")
	m.cleanupGhostSubdomainTargets(ctx, "example.org")
	require.NotNil(t, get(conflict), "conflicting metadata must survive")
	require.Equal(t, "kept", get(parent).Memo)
	broken := insert("third.example.org", "", "")
	_, err := m.coll.UpdateByID(ctx, parent, bson.M{"$set": bson.M{"labels": nil}})
	require.NoError(t, err)
	m.cleanupGhostSubdomainTargets(ctx, "example.org")
	require.NotNil(t, get(broken), "failed parent merge")
}

func TestAssetTargetPageIsStableAndLiteral(t *testing.T) {
	db, cleanup := mongoTestDB(t)
	defer cleanup()
	ctx := t.Context()
	m := NewAssetTargetMetaModel(db)
	for _, value := range []string{"a.example.org", "b.example.org", "a-example.org"} {
		require.NoError(t, m.Upsert(ctx, &AssetTargetMeta{
			Id: EncodeTargetID(AssetTargetTypeDomain, value), TargetType: "domain", TargetValue: value,
		}))
	}
	list := func(query string, page int) []AssetTargetMeta {
		t.Helper()
		docs, _, err := m.FindPage(ctx, "", query, nil, page, 2, "", "", "", "", false)
		require.NoError(t, err)
		return docs
	}
	require.Empty(t, list("[", 1))
	require.Len(t, list("a.", 1), 1)
	require.Empty(t, list("", math.MaxInt))
	first := list("", 1)
	last := list("", 2)
	require.Len(t, first, 2)
	require.Len(t, last, 1)
	require.Equal(t, "a-example.org", first[0].TargetValue)
	require.Equal(t, "b.example.org", last[0].TargetValue)
}

func TestNeedsRefresh(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name string
		doc  *AssetTargetMeta
		want bool
	}{
		{"nil 文档", nil, true},
		{"从未计算过快照", &AssetTargetMeta{LastScanTime: now}, true},
		{
			"快照新鲜且资产无更新",
			&AssetTargetMeta{LastScanTime: now.Add(-time.Minute), RiskUpdatedAt: now},
			false,
		},
		{
			"快照超过 maxAge",
			&AssetTargetMeta{LastScanTime: now.Add(-time.Hour), RiskUpdatedAt: now.Add(-31 * time.Minute)},
			true,
		},
		{
			// 扫描完成后 last_scan_time 被资产反推同步推进，晚于快照计算时间 → 立即重算
			"资产在快照后有更新（扫描完成）",
			&AssetTargetMeta{LastScanTime: now, RiskUpdatedAt: now.Add(-time.Minute)},
			true,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := NeedsRefresh(c.doc, 30*time.Minute); got != c.want {
				t.Errorf("NeedsRefresh() = %v, want %v", got, c.want)
			}
		})
	}
}
