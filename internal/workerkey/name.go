// Package workerkey protects the Redis namespace shared by worker records and internal state.
package workerkey

import "strings"

// ValidName keeps a worker name in one Redis key segment. Check trimmed input
// without rewriting the stored name of an existing worker.
func ValidName(name string) bool {
	switch strings.TrimSpace(name) {
	case "", "install_key", "load":
		return false
	}
	return !strings.Contains(name, ":")
}
