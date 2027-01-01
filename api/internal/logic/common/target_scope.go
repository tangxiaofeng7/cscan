package common

import (
	"context"
	"fmt"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/mongo"
)

const (
	TargetBlacklistedMsg      = "%d 个目标命中全局黑名单，请移除后再提交"
	TargetRulesUnavailableMsg = "黑名单规则读取失败，请稍后重试"
)

// TargetScopeRefusal returns a non-empty refusal message when any target line hits the
// global blacklist or the rules cannot be read. The worker enforces the same rules again
// at execution time.
func TargetScopeRefusal(ctx context.Context, db *mongo.Database, target string) string {
	count, err := BlacklistedTargetCount(ctx, db, target)
	switch {
	case err != nil:
		logx.WithContext(ctx).Errorf("[TargetScope] read blacklist rules failed: %v", err)
		return TargetRulesUnavailableMsg
	case count > 0:
		return fmt.Sprintf(TargetBlacklistedMsg, count)
	}
	return ""
}
