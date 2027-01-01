package logic

import (
	"time"

	"cscan/internal/model"
)

// 同一域名或 IP 可能对应多条资产。取最早的有效时间，与查询顺序无关。
type firstObservations map[string]time.Time

func (seen firstObservations) record(key string, asset *model.Asset) {
	if key == "" {
		return
	}
	at := asset.FirstSeenTime
	if at.IsZero() {
		at = asset.CreateTime
	}
	if previous := seen[key]; previous.IsZero() || (!at.IsZero() && at.Before(previous)) {
		seen[key] = at
	}
}

func (seen firstObservations) newCount(now time.Time) int {
	since := now.Add(-24 * time.Hour)
	count := 0
	for _, first := range seen {
		if !first.Before(since) && !first.After(now) {
			count++
		}
	}
	return count
}
