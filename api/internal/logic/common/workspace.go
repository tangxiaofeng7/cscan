package common

import (
	"context"
	"errors"

	"cscan/api/internal/svc"
	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

// LoadOrgMap 每次仅核对已获准展示的当前页，其他实例的更名和删除也能及时生效。
func LoadOrgMap(ctx context.Context, svcCtx *svc.ServiceContext, ids ...string) (map[string]string, error) {
	seen := make(map[primitive.ObjectID]bool, len(ids))
	keys := make([]primitive.ObjectID, 0, len(ids))
	for _, raw := range ids {
		id, err := primitive.ObjectIDFromHex(raw)
		if err != nil || id.IsZero() || id.Hex() != raw || seen[id] {
			continue
		}
		seen[id] = true
		keys = append(keys, id)
	}
	if len(keys) == 0 {
		return map[string]string{}, nil
	}
	if svcCtx.OrganizationModel == nil {
		return nil, errors.New("organization model unavailable")
	}
	return svcCtx.OrganizationModel.FindNames(ctx, keys)
}

func LoadAssetOrgMap(ctx context.Context, svcCtx *svc.ServiceContext, assets []model.Asset) (map[string]string, error) {
	ids := make([]string, len(assets))
	for i := range assets {
		ids[i] = assets[i].OrgId
	}
	return LoadOrgMap(ctx, svcCtx, ids...)
}
