package common

import (
	"context"
	"errors"
	"strings"

	"cscan/internal/model"
	"cscan/pkg/utils"

	"go.mongodb.org/mongo-driver/mongo"
)

// BlacklistedTargetCount reports how many target lines hit the global blacklist. A failure
// to read the rules is returned so callers can refuse the task instead of scanning unbounded.
// No configuration document at all means no rules.
func BlacklistedTargetCount(ctx context.Context, db *mongo.Database, target string) (int, error) {
	rules, err := model.NewBlacklistConfigModel(db).GetRules(ctx)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	matcher := utils.NewBlacklistMatcher(rules)
	if matcher.IsEmpty() {
		return 0, nil
	}
	count := 0
	for _, line := range strings.Split(target, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if matcher.IsBlacklisted(line) {
			count++
		}
	}
	return count, nil
}
