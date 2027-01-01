package sysresources

import (
	"runtime"

	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/host"
	"github.com/shirou/gopsutil/v3/mem"
)

// Snapshot 记录系统资源，容量以字节计。百分比为 nil 表示该项采集失败。
type Snapshot struct {
	CPUPercent    *float64 `json:"cpuPercent"`
	CPUCores      int      `json:"cpuCores"`
	MemoryPercent *float64 `json:"memoryPercent"`
	MemoryUsed    uint64   `json:"memoryUsed"`
	MemoryTotal   uint64   `json:"memoryTotal"`
	DiskPercent   *float64 `json:"diskPercent"`
	DiskFree      uint64   `json:"diskFree"`
	DiskTotal     uint64   `json:"diskTotal"`
	UptimeSeconds uint64   `json:"uptimeSeconds"`
}

func percent(value float64) *float64 {
	if value >= 0 && value <= 100 {
		return &value
	}
	return nil
}

// Collect 采集当前节点资源。CPU 为两次采样间的平均值，磁盘取工作目录所在分区。
func Collect() Snapshot {
	s := Snapshot{CPUCores: runtime.NumCPU()}
	if usage, err := cpu.Percent(0, false); err == nil && len(usage) > 0 {
		s.CPUPercent = percent(usage[0])
	}
	if m, err := mem.VirtualMemory(); err == nil && m.Total > 0 && m.Used <= m.Total {
		s.MemoryUsed, s.MemoryTotal = m.Used, m.Total
		s.MemoryPercent = percent(m.UsedPercent)
	}
	if d, err := disk.Usage("."); err == nil && d.Total > 0 && d.Free <= d.Total {
		s.DiskFree, s.DiskTotal = d.Free, d.Total
		s.DiskPercent = percent(d.UsedPercent)
	}
	if uptime, err := host.Uptime(); err == nil {
		s.UptimeSeconds = uptime
	}
	return s
}
