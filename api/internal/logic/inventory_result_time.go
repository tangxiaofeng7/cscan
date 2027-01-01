package logic

import "time"

// Preserve the instant across browsers in different time zones.
func inventoryResultTime(stamp time.Time) string {
	if stamp.IsZero() {
		return ""
	}
	return stamp.UTC().Format(time.RFC3339)
}
