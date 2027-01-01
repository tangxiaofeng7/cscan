package sysresources

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/shirou/gopsutil/v3/mem"
)

// MemoryLimit 返回本进程可用的内存上限（字节）：容器限制与物理内存中的较小者，无法取得时为 0。
func MemoryLimit() uint64 {
	limit := cgroupLimit("/sys/fs/cgroup")
	if m, err := mem.VirtualMemory(); err == nil && m.Total > 0 && (limit == 0 || m.Total < limit) {
		return m.Total
	}
	return limit
}

// cgroupLimit 读取 cgroup v2（memory.max）或 v1（memory.limit_in_bytes）的内存限制，未设置时返回 0。
func cgroupLimit(root string) uint64 {
	for _, name := range []string{"memory.max", filepath.Join("memory", "memory.limit_in_bytes")} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			continue
		}
		// v2 未限制时内容为 max，v1 未限制时是接近上限的大数，后者由物理内存兜住。
		limit, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
		if err != nil {
			return 0
		}
		return limit
	}
	return 0
}
