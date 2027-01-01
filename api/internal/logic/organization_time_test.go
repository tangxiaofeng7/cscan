package logic

import (
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestOrganizationListLocalCreateTime(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("UTC_midnight_boundary", func(mt *mtest.T) {
		// MongoDB stores UTC. In CI (Asia/Shanghai) the stored date is still
		// December 31, while the organization list must show January 1.
		stored := time.Date(2026, time.January, 1, 0, 5, 6, 0, time.Local).UTC()
		mt.AddMockResponses(
			reportCursor("organization", bson.D{{Key: "n", Value: 1}}),
			reportCursor("organization", bson.D{{Key: "create_time", Value: stored}}),
		)
		store := &svc.ServiceContext{OrganizationModel: model.NewOrganizationModel(mt.DB)}
		resp, err := NewOrganizationListLogic(mt.Context(), store).OrganizationList(&types.PageReq{Page: 1, PageSize: 10})
		require.NoError(mt, err)
		require.Zero(mt, resp.Code)
		require.Len(mt, resp.List, 1)
		require.Equal(mt, "2026-01-01 00:05:06", resp.List[0].CreateTime)
	})
}
