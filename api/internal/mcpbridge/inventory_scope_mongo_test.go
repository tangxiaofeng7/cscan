package mcpbridge

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestMCPInventorySummaryScopeMongo(t *testing.T) {
	f := newInsightFixture(t)
	org, task := f.org.Hex(), f.task.Hex()
	// The fixture includes malformed array owners in both collections.
	counts := f.call(t, "get_inventory_summary", bson.M{"id": org}, true)
	require.EqualValues(t, 2, counts["assets"])
	require.EqualValues(t, 1, counts["tasks"])
	require.EqualValues(t, 1, f.call(t, "list_tasks", bson.M{}, true)["total"])
	projects := f.call(t, "list_projects_data", bson.M{"search": org}, true)
	rows := projects["result"].(map[string]any)["All"].([]any)
	require.Len(t, rows, 1)
	require.EqualValues(t, 2, rows[0].(map[string]any)["AssetCount"])

	_, err := f.db.Collection("asset").InsertMany(t.Context(), []any{
		bson.M{"org_id": org, "taskId": task, "host": "192.0.2.8"},
		bson.M{"org_id": org, "taskId": fixtureUUID, "host": "192.0.2.7"},
		bson.M{"org_id": org, "taskId": fixtureUUID + "-2", "host": "192.0.2.7"},
		bson.M{"org_id": org, "taskId": task + "-3", "host": "192.0.2.8"},
		bson.M{"org_id": org, "taskId": task, "business_task_id": "", "host": "192.0.2.9"},
		bson.M{"org_id": org, "taskId": bson.A{task}},
		bson.M{"org_id": org, "business_task_id": bson.A{task}},
		bson.M{"org_id": f.other.Hex(), "taskId": fixtureUUID},
	})
	require.NoError(t, err)
	args := bson.M{"id": org, "taskId": task}
	counts = f.call(t, "get_inventory_summary", args, true)
	require.EqualValues(t, 5, counts["assets"])
	require.EqualValues(t, 2, counts["addresses"])
	require.EqualValues(t, 1, counts["businessApps"])
	require.EqualValues(t, 1, counts["tasks"])
	f.call(t, "get_inventory_summary", bson.M{"id": org, "taskId": f.otherTask.Hex()}, false)
	_, err = f.db.Collection("maintask").UpdateByID(t.Context(), f.otherTask, bson.M{"$set": bson.M{"task_id": fixtureUUID + "-2"}})
	require.NoError(t, err)
	f.call(t, "get_inventory_summary", args, false)
}

func TestMCPManualInventoryRejectsAmbiguousOwnersMongo(t *testing.T) {
	f := newInsightFixture(t)
	org := f.empty.Hex()
	assets := f.db.Collection("asset")
	manual := func(host string, owner any) bson.M {
		return bson.M{"source": "import", "service": "https", "port": 443, "host": host, "org_id": owner}
	}
	_, err := assets.InsertMany(t.Context(), []any{
		manual("192.0.2.10", org), manual("192.0.2.11", bson.A{org, f.other.Hex()}),
	})
	require.NoError(t, err)
	args := bson.M{"asset_type": "asset", "filter": bson.M{"project": bson.A{org}}}
	require.EqualValues(t, 1, f.call(t, "count_assets", args, true)["total"])
	// A malformed owner on a second row cannot prove exclusive ownership.
	_, err = assets.InsertOne(t.Context(), manual("192.0.2.10", bson.A{org, f.other.Hex()}))
	require.NoError(t, err)
	f.call(t, "count_assets", args, false)
}

func TestMCPInventorySiteRecordsMongo(t *testing.T) {
	f := newInsightFixture(t)
	org := f.empty.Hex()
	_, err := f.db.Collection("asset").InsertMany(t.Context(), []any{
		bson.M{"org_id": org, "host": "one.test", "port": 443, "service": "https"},
		bson.M{"org_id": org, "host": "one.test", "port": 80, "title": privateSample},
		bson.M{"org_id": org, "host": "two.test", "port": 80, "screenshot": privateSample},
		bson.M{"org_id": org, "host": "three.test", "port": 80, "is_http": true},
		bson.M{"org_id": org, "host": "placeholder.test", "port": 0, "is_http": true},
		bson.M{"org_id": org, "host": "other.test", "port": 80, "service": "tcp"},
		bson.M{"org_id": bson.A{org}, "host": "invalid.test", "port": 80, "is_http": true},
	})
	require.NoError(t, err)
	quality := f.call(t, "get_inventory_quality", bson.M{"projectId": org}, true)
	require.EqualValues(t, 6, quality["total"])
	require.EqualValues(t, 4, quality["web"])
	page := f.call(t, "list_inventory_records", bson.M{"projectId": org, "filter": "web"}, true)
	require.Equal(t, quality["web"], page["total"])
	require.Len(t, page["list"], 4)
	for _, row := range page["list"].([]any) {
		require.Equal(t, true, row.(map[string]any)["web"])
	}
	distribution := f.call(t, "get_asset_distribution", bson.M{"projectId": org, "groupBy": "site"}, true)
	require.EqualValues(t, 3, distribution["total"])
	require.EqualValues(t, 2, distribution["buckets"])
}
