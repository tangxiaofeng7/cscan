package worker

import "fmt"

func formatPocPhaseLog(result PhaseResult) string {
	c := result.Coverage
	message := fmt.Sprintf("漏洞扫描结束：状态 %s，输入资产 %d，已尝试 %d，成功 %d，未覆盖 %d",
		result.Status, c.Input, c.Attempted, c.Succeeded, c.Uncovered)
	for _, detail := range []struct {
		label string
		count int
	}{
		{"失败", c.Failed},
		{"超时", c.TimedOut},
		{"跳过", c.Skipped},
		{"未确认", c.Unconfirmed},
	} {
		if detail.count > 0 {
			message += fmt.Sprintf("，%s %d", detail.label, detail.count)
		}
	}
	return fmt.Sprintf("%s，漏洞 %d", message, result.Vulnerabilities)
}
