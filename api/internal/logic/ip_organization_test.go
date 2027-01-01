package logic

import (
	"strings"
	"testing"

	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestIPOrganizationIDs(t *testing.T) {
	first := primitive.ObjectID{1, 2, 0xaf}
	second := primitive.ObjectID{3, 4, 0xaf}
	rows := []model.IPAggResult{
		{}, // 缺失或冲突时聚合层输出空字符串
		{OrgId: primitive.NilObjectID.Hex()},
		{OrgId: "unknown"},
		{OrgId: strings.ToUpper(second.Hex())},
	}
	require.Empty(t, ipOrganizationIDs(rows))
	rows = append(rows, model.IPAggResult{OrgId: first.Hex()}, model.IPAggResult{OrgId: first.Hex()})
	require.Equal(t, []primitive.ObjectID{first}, ipOrganizationIDs(rows))
	rows = append(rows, model.IPAggResult{OrgId: second.Hex()})
	require.Equal(t, []primitive.ObjectID{first, second}, ipOrganizationIDs(rows))
}
