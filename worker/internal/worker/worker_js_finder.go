package worker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"cscan/internal/model"
	"cscan/internal/scanner"
	"cscan/internal/scheduler"
)

// executeJSFinder returns the findings so far and the phase error, if any. Findings are
// streamed as targets finish, so a timeout still yields partial results.
func (w *Worker) executeJSFinder(ctx context.Context, task *scheduler.TaskInfo, assets []*scanner.Asset, config *scheduler.JSFinderConfig, cfg *model.JSFinderConfig, orgId string) (found []*scanner.JSFinderResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			w.taskLog(task.TaskId, LevelError, "JSFinder panic recovered: %v, stack: %s", r, string(getStackTrace()))
			found, err = nil, fmt.Errorf("js scan panic: %v", r)
		}
	}()

	var httpAssets []*scanner.Asset
	for _, asset := range assets {
		if asset.IsHTTP || scanner.IsHTTPService(asset.Service, asset.Port) {
			httpAssets = append(httpAssets, asset)
		}
	}

	if len(httpAssets) == 0 {
		w.taskLog(task.TaskId, LevelInfo, "JSFinder: skipped (no HTTP assets)")
		return nil, nil
	}

	threads := config.Threads
	if threads <= 0 {
		threads = 10
	}
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 10
	}

	// nil 表示用户未显式设置，默认视为 true；&false 表示用户明确关闭
	enableSourcemap := config.EnableSourcemap == nil || *config.EnableSourcemap
	enableUnauthCheck := config.EnableUnauthCheck == nil || *config.EnableUnauthCheck

	w.taskLog(task.TaskId, LevelInfo, "JSFinder: %d HTTP assets, threads=%d, timeout=%ds, sourcemap=%v, unauth=%v",
		len(httpAssets), threads, timeout, enableSourcemap, enableUnauthCheck)

	jsScanner, ok := w.scanners["jsfinder"]
	if !ok {
		w.taskLog(task.TaskId, LevelError, "JSFinder: scanner not found")
		return nil, errors.New("js scan: scanner not available")
	}

	opts := &scanner.JSFinderOptions{
		HighRiskRoutes:       cfg.HighRiskRoutes,
		AuthRequiredKeywords: cfg.AuthRequiredKeywords,
		SensitiveKeywords:    cfg.SensitiveKeywords,
		DomainBlacklist:      cfg.DomainBlacklist,
		Threads:              threads,
		Timeout:              timeout,
		EnableSourcemap:      enableSourcemap,
		EnableUnauthCheck:    enableUnauthCheck,
		OnResultFound: func(results []*scanner.JSFinderResult) {
			// 流式入库：单目标完成后立即保存
			var schedResults []*JSFinderResultItem
			for _, r := range results {
				schedResults = append(schedResults, &JSFinderResultItem{
					Authority:        r.Authority,
					Host:             r.Host,
					Port:             r.Port,
					URL:              r.URL,
					Severity:         r.Severity,
					VulName:          r.VulName,
					Result:           r.Result,
					Tags:             r.Tags,
					MatcherName:      r.MatcherName,
					ExtractedResults: r.ExtractedResults,
					CurlCommand:      r.CurlCommand,
					Request:          r.Request,
					Response:         r.Response,
				})
			}
			w.saveJSFinderResultWithFallback(ctx, task.MainTaskId, schedResults)
		},
	}

	jsTaskLogger := func(level, format string, args ...interface{}) {
		w.taskLog(task.TaskId, level, format, args...)
	}

	// 阶段总超时 = 单目标超时 × 资产数 ÷ 线程数（与端口识别/目录扫描一致），
	// 确保 JS 扫描阶段有硬上限，不会因大量 JS 文件/接口而无限运行。
	jsTotalTimeout := timeout * len(httpAssets) / threads
	if jsTotalTimeout < 60 {
		jsTotalTimeout = 60
	}
	w.taskLog(task.TaskId, LevelInfo, "JSFinder: total timeout=%ds (single=%ds, assets=%d, threads=%d)",
		jsTotalTimeout, timeout, len(httpAssets), threads)
	jsCtx, jsCancel := context.WithTimeout(ctx, time.Duration(jsTotalTimeout)*time.Second)
	defer jsCancel()

	result, err := jsScanner.Scan(jsCtx, &scanner.ScanConfig{
		Assets:     httpAssets,
		Options:    opts,
		MainTaskId: task.MainTaskId,
		TaskLogger: jsTaskLogger,
		OnProgress: w.makeOnProgress(task, "JSFinder扫描"),
	})

	// 检查是否被停止
	if ctx.Err() == context.Canceled || w.checkTaskControl(ctx, task) == "STOP" {
		w.taskLog(task.TaskId, LevelInfo, "JSFinder: task stopped")
		return nil, nil
	}

	partial := result != nil && len(result.JSFinderResults) > 0

	// 检查是否超时：已流式保存的结果保留，剩余目标计入超时
	if jsCtx.Err() == context.DeadlineExceeded {
		w.taskLog(task.TaskId, LevelWarn, "JSFinder: timed out after %ds, using partial results", jsTotalTimeout)
		if partial {
			return result.JSFinderResults, jsCtx.Err()
		}
		return nil, jsCtx.Err()
	}

	if err != nil {
		w.taskLog(task.TaskId, LevelError, "JSFinder error: %v", err)
		if partial {
			return result.JSFinderResults, err
		}
		return nil, err
	}

	if !partial {
		w.taskLog(task.TaskId, LevelInfo, "JSFinder: no findings")
		return nil, nil
	}

	w.taskLog(task.TaskId, LevelInfo, "JSFinder: completed, found %d findings", len(result.JSFinderResults))
	return result.JSFinderResults, nil
}

// parseStatusCode 解析状态码字符串为整数
func parseStatusCode(status string) int {
	if status == "" {
		return 0
	}
	var code int
	fmt.Sscanf(status, "%d", &code)
	return code
}
