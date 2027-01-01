package logic

import (
	"context"

	"cscan/api/internal/logic/common"
	"cscan/api/internal/svc"
)

// targetScopeRefusal returns a non-empty refusal message when any target line hits the
// global blacklist or the rules cannot be read. The worker enforces the same rules again
// at execution time.
func targetScopeRefusal(ctx context.Context, svcCtx *svc.ServiceContext, target string) string {
	return common.TargetScopeRefusal(ctx, svcCtx.MongoDB, target)
}
