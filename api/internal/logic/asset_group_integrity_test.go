package logic

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestGroupReadsMustSucceedBeforeDeleting(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	assets := s.GetAssetModel()
	require.NoError(t, assets.Insert(ctx, &model.Asset{Host: "example.org"}))
	_, err := s.MongoDB.Collection("maintask").InsertOne(ctx, bson.M{"target": 123})
	require.NoError(t, err)
	resp, err := NewDeleteAssetGroupLogic(ctx, s).DeleteAssetGroup(&types.DeleteAssetGroupReq{Domain: "example.org"})
	require.NoError(t, err)
	require.NotZero(t, resp.Code)
	count, err := assets.Count(ctx, bson.M{})
	require.NoError(t, err)
	require.EqualValues(t, 1, count)
}

func TestGroupListBounds(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	require.NoError(t, s.GetAssetModel().Insert(ctx, &model.Asset{Host: "example.org"}))
	list := NewAssetGroupsLogic(ctx, s)
	resp, err := list.AssetGroups(&types.AssetGroupsReq{})
	require.NoError(t, err)
	require.Len(t, resp.List, 1)
	resp, err = list.AssetGroups(&types.AssetGroupsReq{Page: math.MaxInt, PageSize: 20})
	require.NoError(t, err)
	require.Empty(t, resp.List)
}

func TestTargetEditIsAtomic(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	// 用集合校验器拒绝第二个字段，确保失败时第一个字段也不落库。
	require.NoError(t, s.MongoDB.RunCommand(ctx, bson.D{
		{Key: "create", Value: "asset_target_meta"},
		{Key: "validator", Value: bson.M{"memo": bson.M{"$ne": "invalid"}}},
	}).Err())
	meta := s.GetAssetTargetMetaModel()
	require.NoError(t, meta.EnsureForAsset(ctx, "example.org", "", []string{"old"}))
	const id = "domain:example.org"
	edit := NewAssetTargetUpdateLogic(ctx, s)
	memo := "invalid"
	before := &model.InventoryDetails{Labels: []string{"old"}, Memo: new(string)}
	s.QueryCache.Set("asset_stat", 1)
	err := edit.AssetTargetUpdate(&types.AssetTargetUpdateReq{TargetId: id, Labels: []string{"new"}, Memo: &memo, Expected: before})
	require.Error(t, err)
	var problem *xerr.CodeError
	require.NotErrorAs(t, err, &problem)
	require.False(t, s.QueryCache.Exists("asset_stat"))
	got, err := meta.FindByID(ctx, id)
	require.NoError(t, err)
	require.Equal(t, []string{"old"}, got.Labels)
	memo = "ok"
	require.NoError(t, edit.AssetTargetUpdate(&types.AssetTargetUpdateReq{TargetId: id, Labels: []string{}, Memo: &memo, Expected: before}))
	got, err = meta.FindByID(ctx, id)
	require.NoError(t, err)
	require.Empty(t, got.Labels)
	require.Equal(t, "ok", got.Memo)
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	err = NewAssetTargetUpdateLogic(cancelled, s).AssetTargetUpdate(&types.AssetTargetUpdateReq{
		TargetId: id, Memo: &memo, Expected: &model.InventoryDetails{Memo: &memo},
	})
	require.ErrorIs(t, err, context.Canceled)
}

func TestInventoryOverviewFreshDetails(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	const id = "domain:example.org"
	overview := NewAssetStatLogic(ctx, s)
	read := func() *types.AttackSurfaceTarget {
		t.Helper()
		res, err := overview.AssetStat(&types.AssetStatReq{TargetId: id})
		require.NoError(t, err)
		require.NotNil(t, res.Data.Target)
		require.NotEmpty(t, res.Data.Metrics)
		return res.Data.Target
	}
	require.NoError(t, s.GetAssetTargetMetaModel().EnsureForAsset(ctx, "example.org", "", []string{"first"}))
	first := read()
	require.False(t, first.Missing)
	require.Equal(t, []string{"first"}, first.Labels)
	// 模拟另一个实例写入，本进程的指标缓存不应提供编辑原值。
	meta := s.MongoDB.Collection("asset_target_meta")
	filter := bson.M{"_id": id}
	_, err := meta.UpdateOne(ctx, filter, bson.M{"$set": bson.M{
		"memo": "second", "labels": bson.A{}, "color_tag": "blue", "archived": true, "registration_revision": 3,
	}})
	require.NoError(t, err)
	second := read()
	require.Equal(t, "second", second.Memo)
	require.Empty(t, second.Labels)
	require.Equal(t, "blue", second.ColorTag)
	require.True(t, second.Archived)
	require.EqualValues(t, 3, second.RegistrationRevision)
	require.Empty(t, first.Memo)
	_, err = meta.DeleteOne(ctx, filter)
	require.NoError(t, err)
	require.True(t, read().Missing)
	require.Equal(t, "second", second.Memo)
}

func TestInventoryDetailPlaceholder(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	const id = "domain:example.org"
	require.NoError(t, s.GetAssetModel().Insert(ctx, &model.Asset{Host: "example.org", Port: 80}))
	detail := NewAssetTargetDetailLogic(ctx, s)
	check := func(missing bool) {
		t.Helper()
		res, err := detail.AssetTargetDetail(&types.AssetTargetDetailReq{TargetId: id})
		require.NoError(t, err)
		require.Equal(t, id, res.Data.Meta.Id)
		body, err := json.Marshal(res.Data)
		require.NoError(t, err)
		var data map[string]any
		require.NoError(t, json.Unmarshal(body, &data))
		if missing {
			require.Equal(t, true, data["missing"])
		} else {
			require.NotContains(t, data, "missing")
		}
	}
	meta := s.GetAssetTargetMetaModel()
	check(true)
	stored, err := meta.FindByID(ctx, id)
	require.NoError(t, err)
	require.Nil(t, stored)
	require.NoError(t, meta.EnsureForAsset(ctx, "example.org", "", nil))
	check(false)
}
