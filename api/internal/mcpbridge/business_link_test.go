package mcpbridge

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestInventoryBusinessTaskLink(t *testing.T) {
	link := "registered"
	none := ""
	require.Equal(t, link, (inventoryRow{Task: link}).linkedTask())
	require.Equal(t, link, (inventoryRow{Task: "later", BusinessTask: &link}).linkedTask())
	require.Empty(t, (inventoryRow{Task: "later", BusinessTask: &none}).linkedTask())
	require.Equal(t, bson.A{
		bson.M{"business_task_id": link},
		bson.M{"business_task_id": bson.M{"$exists": false}, "taskId": link},
	}, inventoryTaskMatch(link))
}
