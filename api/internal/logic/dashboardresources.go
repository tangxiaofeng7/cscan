package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/maphash"
	"os"
	"slices"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/internal/sysresources"
)

type ResourceNode struct {
	Name      string                `json:"name"`
	Online    bool                  `json:"online"`
	SampledAt string                `json:"sampledAt"`
	Resources sysresources.Snapshot `json:"resources"`
}

type DashboardResourceData struct {
	Host               ResourceNode   `json:"host"`
	Workers            []ResourceNode `json:"workers"`
	WorkersUnavailable bool           `json:"workersUnavailable"`
}

var resourceAliasSeed = maphash.MakeSeed()

// 独立缓存主机采样，重试不完整的节点列表时仍保留 CPU 测量间隔。
func DashboardResources(ctx context.Context, s *svc.ServiceContext) (DashboardResourceData, error) {
	const ttl = 5 * time.Second
	host, err := s.QueryCache.GetOrSetWithTTL("dashboard_host_resources", ttl, func() (any, error) {
		name, _ := os.Hostname()
		return ResourceNode{Name: name, Online: true, Resources: sysresources.Collect(), SampledAt: time.Now().UTC().Format(time.RFC3339)}, nil
	})
	if err != nil {
		return DashboardResourceData{}, err
	}
	cached, err := s.QueryCache.GetOrSetIf("dashboard_resources", ttl, func() (any, bool, error) {
		workers, incomplete := workerResources(ctx, s)
		return DashboardResourceData{Workers: workers, WorkersUnavailable: incomplete}, !incomplete, nil
	})
	if err != nil {
		return DashboardResourceData{}, err
	}
	data := cached.(DashboardResourceData)
	data.Host = host.(ResourceNode)
	// 未获节点列表权限的用户只看资源。使用进程内稳定的代号，避免节点增减时串接趋势。
	showNames := middleware.CanReadResourceNames(ctx)
	if !showNames || !publicSettingText(data.Host.Name) {
		data.Host.Name = ""
	}
	data.Workers = slices.Clone(data.Workers)
	for i, worker := range data.Workers {
		if !showNames || !publicSettingText(worker.Name) {
			data.Workers[i].Name = fmt.Sprintf("Worker %08X", uint32(maphash.String(resourceAliasSeed, worker.Name)))
		}
	}
	return data, nil
}

func workerResources(ctx context.Context, s *svc.ServiceContext) ([]ResourceNode, bool) {
	// 两种心跳都维护逻辑节点集合。只读这些键，避免重复读取 instance 记录或触发额外心跳。
	names, err := s.RedisClient.SMembers(ctx, "cscan:workers").Result()
	if err != nil {
		return []ResourceNode{}, true
	}
	slices.Sort(names)
	nodes := make([]ResourceNode, 0, len(names))
	incomplete := false
	for batch := range slices.Chunk(names, 256) {
		keys := make([]string, len(batch))
		for i, name := range batch {
			keys[i] = "cscan:worker:" + name
		}
		values, err := s.RedisClient.MGet(ctx, keys...).Result()
		if err != nil {
			return nodes, true
		}
		for i, value := range values {
			if value == nil { // 心跳 TTL 到期后集合中可能仍保留旧名称。
				continue
			}
			var beat struct {
				Name      string                 `json:"workerName"`
				Updated   string                 `json:"updateTime"`
				SampledAt string                 `json:"sampledAt"`
				CPU       *float64               `json:"cpuLoad"`
				Memory    *float64               `json:"memUsed"`
				Resources *sysresources.Snapshot `json:"resources"`
			}
			raw, ok := value.(string)
			if !ok || json.Unmarshal([]byte(raw), &beat) != nil || beat.Name == "" || beat.Name != batch[i] {
				incomplete = true
				continue
			}
			sampled := workerSampleTime(beat.SampledAt, beat.Updated)
			node := ResourceNode{Name: beat.Name, Online: time.Since(sampled) < workerOnlineThreshold}
			if !sampled.IsZero() {
				node.SampledAt = sampled.UTC().Format(time.RFC3339)
			}
			if node.Online {
				if beat.Resources != nil {
					node.Resources = *beat.Resources
				} else {
					node.Resources.CPUPercent, node.Resources.MemoryPercent = beat.CPU, beat.Memory
				}
			}
			nodes = append(nodes, node)
		}
	}
	return nodes, incomplete
}
