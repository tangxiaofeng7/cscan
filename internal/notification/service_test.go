package notification

import (
	"testing"

	"cscan/pkg/notify"
	"cscan/pkg/testdb"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
)

func TestNotificationFilterInheritance(t *testing.T) {
	db := testdb.Open(t)
	ctx := t.Context()
	_, err := db.Collection("system_config").InsertOne(ctx, bson.M{
		"key":    "high_risk_filter_config",
		"config": bson.M{"enabled": true, "new_asset_notify": true},
	})
	require.NoError(t, err)
	disabled := &notify.HighRiskFilter{}
	custom := &notify.HighRiskFilter{Enabled: true, HighRiskPorts: []int{443}}
	items := []notify.ConfigItem{
		{},
		{HighRiskFilter: &notify.HighRiskFilter{Enabled: true}},
		{HighRiskFilter: disabled},
		{HighRiskFilter: custom},
	}
	NewService(db, nil).mergeGlobalHighRiskFilter(ctx, items)
	for _, item := range items[:2] {
		require.Equal(t, &notify.HighRiskFilter{Enabled: true, NewAssetNotify: true}, item.HighRiskFilter)
	}
	require.Same(t, disabled, items[2].HighRiskFilter)
	require.Same(t, custom, items[3].HighRiskFilter)
}
