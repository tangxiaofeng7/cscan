package mcpbridge

import (
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestMCPRemediationEffectiveStatusMongo(t *testing.T) {
	f := newInsightFixture(t)
	args := bson.M{"projectId": f.org.Hex(), "taskId": f.task.Hex()}
	expected := map[string]string{f.remedy.Hex(): model.VulStatusFixed}
	for _, tc := range []struct{ stored, review, approval, want string }{
		{"ignored", "", "", "ignored"},
		{"false_positive", "", "", "false_positive"},
		{"accepted", "2099-01-01", privateSample, "accepted"},
		{"accepted", "2099-01-01", "", "open"},
		{"accepted", "2001-01-01", privateSample, "open"},
		{"deferred", "2099-01-01", "", "deferred"},
		{"deferred", "2001-01-01", "", "open"},
	} {
		id := primitive.NewObjectID()
		_, err := f.db.Collection("vul").InsertOne(t.Context(), bson.M{
			"_id": id, "task_id": f.task.Hex(), "status": tc.stored, "fixed_at": f.now,
			"disposition": model.RiskDisposition{Owner: privateSample, Remark: privateSample,
				ApprovalRef: tc.approval, ReviewDate: tc.review},
		})
		require.NoError(t, err)
		expected[id.Hex()] = tc.want
	}

	// The fixture includes a legacy task row without status, and foreign records.
	counts := f.call(t, "get_remediation_summary", args, true)
	for field, want := range map[string]int{
		"total": 9, "open": 4, "fixed": 1, "ignored": 1,
		"falsePositive": 1, "accepted": 1, "deferred": 1, "unknown": 0,
	} {
		require.EqualValues(t, want, counts[field], field)
	}
	page := f.call(t, "list_remediation_records", args, true)
	require.Equal(t, counts["total"], page["total"])
	rows := page["list"].([]any)
	require.Len(t, rows, 9)
	for _, raw := range rows {
		row := raw.(map[string]any)
		id := row["id"].(string)
		want, ok := expected[id]
		if !ok {
			want = model.VulStatusOpen // Legacy row.
		}
		require.Equal(t, want, row["status"], id)
		require.Equal(t, want == model.VulStatusFixed, row["fixedAt"] != nil, id)
		args["recordId"] = id
		require.Equal(t, row, f.call(t, "get_remediation_record", args, true))
		delete(expected, id)
	}
	require.Empty(t, expected)
}
