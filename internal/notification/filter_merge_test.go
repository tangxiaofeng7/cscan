package notification

import (
	"testing"

	"cscan/pkg/notify"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestNotificationFilterDefaults(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("empty conditions", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".system_config", mtest.FirstBatch,
			bson.D{
				{Key: "key", Value: "high_risk_filter_config"},
				{Key: "config", Value: bson.M{"enabled": true, "new_asset_notify": true}},
			}))
		channels := []notify.ConfigItem{
			{},
			{HighRiskFilter: &notify.HighRiskFilter{Enabled: true}},
			{HighRiskFilter: &notify.HighRiskFilter{Enabled: false}},
			{HighRiskFilter: &notify.HighRiskFilter{Enabled: true, HighRiskPorts: []int{443}}},
		}
		NewService(mt.DB, nil).mergeGlobalHighRiskFilter(mt.Context(), channels)
		global := &notify.HighRiskFilter{Enabled: true, NewAssetNotify: true}
		require.Equal(mt, global, channels[0].HighRiskFilter)
		require.Equal(mt, global, channels[1].HighRiskFilter)
		require.Equal(mt, &notify.HighRiskFilter{Enabled: false}, channels[2].HighRiskFilter)
		require.Equal(mt, &notify.HighRiskFilter{Enabled: true, HighRiskPorts: []int{443}}, channels[3].HighRiskFilter)
	})
}
