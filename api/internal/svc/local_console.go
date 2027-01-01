//go:build localconsole

package svc

// LocalLogDirectory exposes only the console container's own empty log directory.
// There is no Docker daemon connection, host log mount or background collector.
func LocalLogDirectory() *LogCollector {
	return NewLogArchive("/local-logs")
}
