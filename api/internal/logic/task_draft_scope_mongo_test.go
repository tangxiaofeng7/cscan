package logic

import (
	"encoding/json"
	"testing"

	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/internal/scheduler"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestMainTaskDraftScopeMongo(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	s.ProfileModel = model.NewTaskProfileModel(s.MongoDB)
	profile := primitive.NewObjectID()
	_, err := s.MongoDB.Collection("task_profile").InsertOne(ctx, bson.M{
		"_id": profile, "config": `{"target":"obsolete.invalid","orgId":"different","extra":true}`,
	})
	require.NoError(t, err)
	editor := NewMainTaskUpdateLogic(ctx, s)
	const saved = `{"target":"old.invalid","orgId":"team","workers":["test-node"],"fingerprint":{"enable":true},"custom":{"nil":null,"large":9007199254740993,"list":[],"flag":false}}`
	const target = "new.invalid"
	records := s.MongoDB.Collection("maintask")
	for _, tc := range []struct {
		name, config, profileID string
	}{
		{"custom", saved, ""},
		{"profile changed", saved, profile.Hex()},
		{"profile removed", saved, primitive.NewObjectID().Hex()},
		{"empty", "", ""},
		{"malformed", "{", profile.Hex()},
		{"array", "[]", ""},
		{"null", "null", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := primitive.NewObjectID()
			revision := int64(3)
			filter := bson.M{"_id": id}
			_, err := records.InsertOne(ctx, bson.M{
				"_id": id, "task_id": id.Hex(), "name": "draft", "status": "CREATED", "draft_revision": revision,
				"config": tc.config, "org_id": "team", "profile_id": tc.profileID, "target": "old.invalid",
				"target_ids": bson.A{"obsolete"}, "legacy": bson.A{nil, false, int64(7)},
			})
			require.NoError(t, err)
			read := func() bson.Raw {
				raw, err := records.FindOne(ctx, filter).Raw()
				require.NoError(t, err)
				return raw
			}
			before := read()
			req := &types.MainTaskUpdateReq{Id: id.Hex(), DraftRevision: &revision, Target: target}
			if tc.config != saved {
				req.Name = "must not be written"
			}
			resp, err := editor.MainTaskUpdate(req)
			require.NoError(t, err)
			after := read()
			if tc.config != saved {
				require.Equal(t, 400, resp.Code)
				require.Contains(t, resp.Msg, "配置")
				require.Equal(t, before, after)
				return
			}
			require.Zero(t, resp.Code, resp.Msg)
			require.Equal(t, target, after.Lookup("target").StringValue())
			var targetIDs []string
			require.NoError(t, after.Lookup("target_ids").Unmarshal(&targetIDs))
			require.Equal(t, []string{model.EncodeTargetID(model.AssetTargetTypeDomain, target)}, targetIDs)
			require.Equal(t, revision+1, after.Lookup("draft_revision").AsInt64())
			var want, got map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(saved), &want))
			require.NoError(t, json.Unmarshal([]byte(after.Lookup("config").StringValue()), &got))
			want["target"] = json.RawMessage(`"new.invalid"`)
			require.Equal(t, want, got)
			for _, key := range []string{"org_id", "profile_id", "name", "status", "legacy"} {
				require.Equal(t, before.Lookup(key), after.Lookup(key), key)
			}
			resp, err = editor.MainTaskUpdate(req)
			require.NoError(t, err)
			require.Equal(t, 409, resp.Code)
			require.Equal(t, after, read())
		})
	}
}

func TestMainTaskDraftRejectEmptyStartMongo(t *testing.T) {
	s := newTestSvcCtxDB(t)
	ctx := t.Context()
	queue := miniredis.RunT(t)
	s.RedisClient = redis.NewClient(&redis.Options{Addr: queue.Addr()})
	defer s.RedisClient.Close()
	s.Scheduler = scheduler.NewScheduler(s.RedisClient)
	records := s.MongoDB.Collection("maintask")
	for _, config := range []string{`{"target":"fixture.invalid"}`, `{"fingerprint":{"enable":false}}`, `{"fingerprint":{"enable":"true"}}`, "null"} {
		id := primitive.NewObjectID()
		_, err := records.InsertOne(ctx, bson.M{
			"_id": id, "task_id": id.Hex(), "status": "CREATED", "target": "fixture.invalid", "config": config,
		})
		require.NoError(t, err)
		before, err := records.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		resp, err := NewMainTaskStartLogic(ctx, s).MainTaskStart(&types.MainTaskControlReq{Id: id.Hex()})
		require.NoError(t, err)
		require.Equal(t, 400, resp.Code, resp.Msg)
		require.Contains(t, resp.Msg, "扫描配置")
		after, err := records.FindOne(ctx, bson.M{"_id": id}).Raw()
		require.NoError(t, err)
		require.Equal(t, before, after)
		require.Empty(t, queue.Keys())
		count, err := s.MongoDB.Collection("task_dispatch_manifest").CountDocuments(ctx, bson.M{})
		require.NoError(t, err)
		require.Zero(t, count)
	}
}
