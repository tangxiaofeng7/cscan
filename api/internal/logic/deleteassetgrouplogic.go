package logic

import (
	"context"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
)

type DeleteAssetGroupLogic struct{}

func NewDeleteAssetGroupLogic(context.Context, *svc.ServiceContext) *DeleteAssetGroupLogic {
	return &DeleteAssetGroupLogic{}
}

// 旧分组只提供域名，不能确认资产归属或共享关系，禁止据此删除资产、任务和历史。
func (*DeleteAssetGroupLogic) DeleteAssetGroup(*types.DeleteAssetGroupReq) (*types.DeleteAssetGroupResp, error) {
	return &types.DeleteAssetGroupResp{
		Code: 410,
		Msg:  "旧版分组删除已停用，请在资产管理中选择具体目标进行归档",
	}, nil
}
