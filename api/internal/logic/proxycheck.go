package logic

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"cscan/api/internal/svc"
	"cscan/internal/egress"
	"cscan/internal/model"

	"github.com/redis/go-redis/v9"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/mongo"
)

const (
	proxyStatusKey = "cscan:proxy:status:"
	proxyStatusTTL = 24 * time.Hour
	// proxyCheckWorkers 限制一次检测同时发出的出口请求数。
	proxyCheckWorkers     = 16
	proxyCredentialLocked = "凭据无法读取，请编辑节点并重新填写密码"
)

// ProxyStatusRequest 选择要检测的节点；NodeIDs 为空表示全部节点。
type ProxyStatusRequest struct {
	NodeIDs []string `json:"nodeIds"`
}

// ProxyStatus 一次出口检测的结果：Domestic 与 Overseas 分别为经出口访问国内、海外目标的链路，任一可达即可用。
// 检测由 API 发起，反映的是 API 所在网络到出口的连通性。
type ProxyStatus struct {
	NodeID    string               `json:"nodeId"`
	OK        bool                 `json:"ok"`
	LatencyMS int64                `json:"latencyMs"`
	ExitIP    string               `json:"exitIp,omitempty"`
	Region    string               `json:"region,omitempty"`
	Error     string               `json:"error,omitempty"`
	Domestic  model.ProxyCheckLink `json:"domestic"`
	Overseas  model.ProxyCheckLink `json:"overseas"`
	CheckedAt time.Time            `json:"checkedAt"`
}

type ProxyStatusPage struct {
	List []ProxyStatus `json:"list"`
}

// CheckProxyNodes 经各出口分别访问国内与海外的探测目标，返回各链路的耗时、出口 IP 与地区，并留存结果供页面展示。
func CheckProxyNodes(ctx context.Context, s *svc.ServiceContext, req ProxyStatusRequest) (ProxyStatusPage, error) {
	db, rdb := s.MongoDB, s.RedisClient
	cfg, err := model.LoadProxyConfig(ctx, db)
	if err != nil {
		return ProxyStatusPage{}, err
	}
	nodes, err := selectProxyNodes(cfg, req.NodeIDs)
	if err != nil {
		return ProxyStatusPage{}, err
	}
	passwords := model.NewProxyPasswords(s.Config.Redis.Pass)
	statuses := make([]ProxyStatus, len(nodes))
	tasks := make([]func(), len(nodes))
	for i, node := range nodes {
		tasks[i] = func() { statuses[i] = checkProxyNode(ctx, node, passwords) }
	}
	runLimited(proxyCheckWorkers, tasks)

	pipe := rdb.Pipeline()
	for _, status := range statuses {
		raw, err := json.Marshal(status)
		if err != nil {
			return ProxyStatusPage{}, err
		}
		// 每个节点一个键：检测哪些节点就只续哪些节点的有效期。
		pipe.Set(ctx, proxyStatusKey+status.NodeID, raw, proxyStatusTTL)
	}
	if _, err := pipe.Exec(ctx); err != nil {
		return ProxyStatusPage{}, err
	}
	records := make([]model.ProxyCheckRecord, len(statuses))
	for i, status := range statuses {
		records[i] = model.ProxyCheckRecord{
			At: status.CheckedAt, NodeID: status.NodeID, NodeName: nodes[i].Name, OK: status.OK,
			LatencyMS: status.LatencyMS, ExitIP: status.ExitIP, Region: status.Region, Error: status.Error,
			Domestic: status.Domestic, Overseas: status.Overseas,
		}
	}
	if model.RecordProxyChecks(ctx, db, records) != nil {
		logx.WithContext(ctx).Error("[ProxyStatus] failed to record check history")
	}
	return ProxyStatusPage{List: statuses}, nil
}

// GetProxyStatus 返回各节点最近一次检测的结果；尚未检测的节点不在列表中。
func GetProxyStatus(ctx context.Context, db *mongo.Database, rdb *redis.Client) (ProxyStatusPage, error) {
	cfg, err := model.LoadProxyConfig(ctx, db)
	if err != nil {
		return ProxyStatusPage{}, err
	}
	keys := make([]string, len(cfg.Nodes))
	for i, node := range cfg.Nodes {
		keys[i] = proxyStatusKey + node.ID
	}
	list := []ProxyStatus{}
	if len(keys) == 0 {
		return ProxyStatusPage{List: list}, nil
	}
	values, err := rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return ProxyStatusPage{}, err
	}
	for i, value := range values {
		if value == nil {
			continue // 未检测或已过期
		}
		raw, ok := value.(string)
		var status ProxyStatus
		// 读不出的记录视为没有结果，不影响其余节点。
		if !ok || json.Unmarshal([]byte(raw), &status) != nil || status.NodeID != cfg.Nodes[i].ID || status.CheckedAt.IsZero() {
			logx.WithContext(ctx).Errorf("[ProxyStatus] discarded unreadable status for node %s", cfg.Nodes[i].ID)
			continue
		}
		redactStoredStatus(status.OK, &status.ExitIP, &status.Region, &status.Error, &status.Domestic, &status.Overseas)
		list = append(list, status)
	}
	return ProxyStatusPage{List: list}, nil
}

// selectProxyNodes 按请求挑选节点；ID 必须存在且不重复。
func selectProxyNodes(cfg model.ProxyConfig, ids []string) ([]model.ProxyNode, error) {
	if len(ids) == 0 {
		return cfg.Nodes, nil
	}
	selected := make([]model.ProxyNode, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		node, ok := proxyNodeByID(cfg, id)
		if !ok || seen[id] {
			return nil, ErrProxyInvalid
		}
		seen[id] = true
		selected = append(selected, node)
	}
	return selected, nil
}

func proxyNodeByID(cfg model.ProxyConfig, id string) (model.ProxyNode, bool) {
	for _, node := range cfg.Nodes {
		if node.ID == id {
			return node, true
		}
	}
	return model.ProxyNode{}, false
}

// runLimited 并发执行全部任务，同时最多 running 个。
func runLimited(running int, tasks []func()) {
	var group sync.WaitGroup
	limit := make(chan struct{}, running)
	for _, task := range tasks {
		group.Add(1)
		go func() {
			defer group.Done()
			limit <- struct{}{}
			defer func() { <-limit }()
			task()
		}()
	}
	group.Wait()
}

// checkProxyNode 检测一个节点；凭据无法解开、出口不可达或两条链路都探测失败都记为不可用并说明原因。
func checkProxyNode(ctx context.Context, node model.ProxyNode, passwords model.ProxyPasswords) ProxyStatus {
	// 时间统一用 UTC，经 JSON 往返后与返回给页面的结果保持一致。
	status := ProxyStatus{NodeID: node.ID, CheckedAt: time.Now().UTC()}
	if node.Protocol == "socks4" {
		status.Error = "SOCKS4 仅支持登记"
		return status
	}
	password, err := passwords.Password(node)
	if err != nil {
		status.Error = proxyCredentialLocked
		return status
	}
	route := egress.NewRoute(egress.Candidate{
		Protocol: node.Protocol, Host: node.Host, Port: node.Port, Username: node.Username, Password: password,
	})
	result, err := route.Probe(ctx)
	if err != nil {
		status.Error = proxyErrorText(err)
		return status
	}
	status.Domestic, status.Overseas = checkLink(result.Domestic), checkLink(result.Overseas)
	status.summarize()
	return status
}

// summarize 由两条链路得出汇总字段：任一链路可达即可用，延迟取可达链路的最低值，出口取海外链路、没有则取国内链路。
func (s *ProxyStatus) summarize() {
	var latencies []int64
	for _, link := range []model.ProxyCheckLink{s.Domestic, s.Overseas} {
		if link.OK {
			latencies = append(latencies, link.LatencyMS)
		}
	}
	if len(latencies) == 0 {
		s.Error = nodeError(s.Domestic.Error, s.Overseas.Error)
		return
	}
	s.OK, s.LatencyMS = true, slices.Min(latencies)
	primary := s.Domestic
	if s.Overseas.OK {
		primary = s.Overseas
	}
	s.ExitIP, s.Region = primary.ExitIP, primary.Region
}

// nodeError 合并两条链路的失败原因；原因相同时只写一次。
func nodeError(domestic, overseas string) string {
	switch {
	case domestic == overseas, domestic == "":
		return overseas
	case overseas == "":
		return domestic
	}
	return "国内：" + domestic + "；海外：" + overseas
}

// checkLink 把链路结果转为对外字段；失败原因只用固定文案，代理返回的内容可能含凭据。
func checkLink(link egress.Link) model.ProxyCheckLink {
	return model.ProxyCheckLink{OK: link.OK, LatencyMS: link.LatencyMS, ExitIP: link.ExitIP, Region: link.Region, Error: linkErrorText(link.Err)}
}

// linkErrorText 说明链路的探测目标为何不可达；代理层面的故障沿用 proxyErrorText。
func linkErrorText(err error) string {
	if err == nil {
		return ""
	}
	var failure *egress.Error
	if errors.As(err, &failure) {
		return proxyErrorText(err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "探测超时"
	}
	return "探测目标不可达"
}

// 代理返回的错误可能含凭据，缓存和响应只使用固定文案。
func proxyErrorText(err error) string {
	var failure *egress.Error
	if errors.As(err, &failure) {
		switch failure.Kind {
		case egress.AuthRejected:
			return "代理认证被拒"
		case egress.Denied:
			return "代理拒绝转发"
		default:
			return "代理不可达"
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "代理检测超时"
	}
	return "代理检测失败"
}
