package worker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"cscan/internal/egress"
	"cscan/internal/model"
	"cscan/internal/scheduler"
)

const (
	scanEgressUnconfirmed  = "扫描出口配置无法确认，已拒绝执行"
	scanEgressNoNode       = "扫描出口不可用，已拒绝执行"
	scanEgressNoCredential = "扫描出口节点凭据不可用，已拒绝执行"
)

var (
	scanEgressSelector = &egress.Selector{}
	// scanPhaseNames 阶段在任务日志中的名称。
	scanPhaseNames = map[string]string{
		"domainscan": "子域名扫描", "portscan": "端口扫描", "portidentify": "端口识别", "fingerprint": "指纹识别",
		"brutescan": "弱口令扫描", "dirscan": "目录扫描", "jsfinder": "JS扫描", "poc": "漏洞扫描",
	}
)

// scanEgress 任务使用的扫描出口：route 为 nil 表示任务的每个阶段都直连。
type scanEgress struct {
	route  *egress.Route
	policy *model.ProxyScanRoute
	// locked 是凭据无法在此 Worker 解开而被跳过的节点数。
	locked int
}

// context 返回执行给定阶段的上下文：这些阶段都未选择经代理时屏蔽出口，即直连。
func (e scanEgress) context(ctx context.Context, phases ...string) context.Context {
	if e.route != nil && e.policy.Proxies(phases...) {
		return ctx
	}
	return egress.Direct(ctx)
}

// describe 生成任务开始时的出口说明：列出经代理的阶段，任务的其余阶段直连。
func (e scanEgress) describe(phases []string) string {
	var via []string
	for _, phase := range phases {
		if e.policy.Proxies(phase) {
			via = append(via, scanPhaseNames[phase])
		}
	}
	if len(via) == len(phases) {
		return fmt.Sprintf("扫描出口：全部扫描流量（含端口探测与 DNS 解析）经代理「%s」（%s）发出，代理不可用时任务失败，不回退直连",
			e.route.Name, e.route.SafeString())
	}
	return fmt.Sprintf("扫描出口：%s经代理「%s」（%s）发出，其余阶段直连；代理不可用时任务失败，不回退直连",
		strings.Join(via, "、"), e.route.Name, e.route.SafeString())
}

// taskProxyPhases 返回任务会执行的扫描阶段：POC 验证与复验沿用漏洞扫描，指纹验证沿用指纹识别。
func taskProxyPhases(taskType, config string) []string {
	switch taskType {
	case "poc_validate", "poc_batch_validate", "vuln_reverify":
		return []string{"poc"}
	case "fingerprint_validate", "active_fingerprint_validate":
		return []string{"fingerprint"}
	}
	parsed, err := scheduler.ParseTaskConfig(config)
	if err != nil {
		// 配置稍后被判定为无效；在那之前仍按全部阶段确认出口。
		return model.ProxyScanPhases
	}
	return enabledTaskPhaseKeys(parsed)
}

// loadTaskEgress 为任务选定扫描出口：未启用或任务没有经代理的阶段时不选定出口，表示直连；读取或选择失败一律拒绝执行，不退回直连。
func (w *Worker) loadTaskEgress(ctx context.Context, phases []string) (scanEgress, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if w.mongoDB == nil || ctx.Err() != nil {
		return scanEgress{}, errors.New(scanEgressUnconfirmed)
	}
	cfg, err := model.LoadProxyConfig(ctx, w.mongoDB)
	if err != nil {
		return scanEgress{}, errors.New(scanEgressUnconfirmed)
	}
	if cfg.ScanRoute == nil || !cfg.ScanRoute.Enabled || !cfg.ScanRoute.Proxies(phases...) {
		return scanEgress{}, nil
	}
	byID := make(map[string]model.ProxyNode, len(cfg.Nodes))
	for _, node := range cfg.Nodes {
		byID[node.ID] = node
	}
	passwords := model.NewProxyPasswords(os.Getenv("CSCAN_REDIS_PASSWORD"))
	var nodes []egress.Candidate
	var locked int
	for _, id := range cfg.ScanRoute.NodeIDs {
		node, ok := byID[id]
		password, err := passwords.Password(node)
		if !ok || err != nil {
			locked++
			continue
		}
		nodes = append(nodes, egress.Candidate{NodeID: node.ID, Name: node.Name, Protocol: node.Protocol, Host: node.Host, Port: node.Port,
			Username: node.Username, Password: password})
	}
	if len(nodes) == 0 {
		return scanEgress{locked: locked}, errors.New(scanEgressNoCredential)
	}
	route, err := scanEgressSelector.Pick(ctx, nodes)
	if err != nil {
		return scanEgress{locked: locked}, errors.New(scanEgressNoNode + "：" + err.Error())
	}
	return scanEgress{route: route, policy: cfg.ScanRoute, locked: locked}, nil
}

// egressSubstitutedTools 列出此出口下改由进程内探测代替启动的工具，写进任务日志说明其流量仍经出口。
func egressSubstitutedTools(route *egress.Route) string {
	var tools []string
	for _, binary := range []string{"masscan", "nmap", "fingerprintx", "naabu", "dnsx"} {
		if route.Substitutes(binary) {
			tools = append(tools, binary)
		}
	}
	return strings.Join(tools, "、")
}
