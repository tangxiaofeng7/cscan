package svc

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"cscan/api/internal/config"
	"cscan/internal/logprivacy"

	"github.com/containerd/errdefs"
	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"github.com/zeromicro/go-zero/core/logx"
)

type logSource interface {
	ContainerList(context.Context, container.ListOptions) ([]container.Summary, error)
	ContainerLogs(context.Context, string, container.LogsOptions) (io.ReadCloser, error)
	Close() error
}

type logFollower struct {
	id     string
	cancel context.CancelFunc
}

// LogCollector 后台持续采集 cscan 容器日志,写入本地文件(按日轮转)
// 模仿 flocks 日志架构: YYYY-MM-DD/{container}.log,自动清理过期文件
type LogCollector struct {
	cli         logSource
	logDir      string
	prefix      string
	registry    string
	extraNames  map[string]struct{}
	retention   int // 保留天数
	maxFileSize int64

	mu        sync.Mutex
	writers   map[string]*dayWriter // container -> current writer
	followers map[string]logFollower
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup

	// 修复 D8：docker.sock ContainerList 失败计数与节流时间，避免 daemon
	// 抖动时 error 刷屏。仅由 discoverLoop 单一 goroutine 访问，无需加锁。
	discoverFails   int
	lastDiscoverErr time.Time
}

// dayWriter 单个容器当天的日志文件写入器
type dayWriter struct {
	file *os.File
	date string
	size int64
	seq  int    // 当日分片序号（修复 M-12：达上限后切分新文件，而非重开同文件）
	name string // 容器名
}

// LogFileInfo 日志文件元信息
type LogFileInfo struct {
	Name    string `json:"name"`    // 容器名
	Date    string `json:"date"`    // YYYY-MM-DD
	Size    int64  `json:"size"`    // 字节
	ModTime string `json:"modTime"` // 修改时间
}

// NewLogArchive opens a read-only archive. It has no Docker client, writer,
// retention policy or background lifecycle to start or stop.
func NewLogArchive(root string) *LogCollector {
	if root == "" {
		return nil
	}
	return &LogCollector{logDir: root}
}

// NewLogCollector 创建日志采集器;若 Docker 不可达返回 error
func NewLogCollector(cfg config.DockerConfig, logDir string, retentionDays int) (*LogCollector, error) {
	opts := []client.Opt{client.FromEnv, client.WithAPIVersionNegotiation()}
	if cfg.Host != "" {
		opts = []client.Opt{client.WithHost(cfg.Host), client.WithAPIVersionNegotiation()}
	}
	cli, err := client.NewClientWithOpts(opts...)
	if err != nil {
		return nil, fmt.Errorf("create docker client: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := cli.Ping(ctx); err != nil {
		_ = cli.Close()
		return nil, fmt.Errorf("ping docker daemon: %w", err)
	}

	if logDir == "" {
		logDir = "log/containers"
	}
	if retentionDays <= 0 {
		retentionDays = 7
	}

	prefix := cfg.ContainerPrefix
	if prefix == "" {
		prefix = "cscan"
	}
	extras := make(map[string]struct{}, len(cfg.ExtraNames))
	for _, n := range cfg.ExtraNames {
		if n != "" {
			extras[n] = struct{}{}
		}
	}

	root, stop := context.WithCancel(context.Background())
	lc := &LogCollector{
		cli:         cli,
		logDir:      logDir,
		prefix:      prefix,
		registry:    cfg.ImageRegistry,
		extraNames:  extras,
		retention:   retentionDays,
		maxFileSize: 200 * 1024 * 1024, // 200MB 单文件上限
		writers:     make(map[string]*dayWriter),
		followers:   make(map[string]logFollower),
		ctx:         root, cancel: stop,
	}
	return lc, nil
}

// Start 启动后台采集循环
func (lc *LogCollector) Start() {
	if lc.cancel == nil {
		return
	}
	// 确保根目录存在
	_ = os.MkdirAll(lc.logDir, 0o755)

	// 启动时清理过期日志
	lc.cleanup()

	// 主循环: 发现容器并为每个容器启动 tail goroutine
	lc.wg.Add(1)
	go lc.discoverLoop()

	// 每日清理 + 轮转检查
	lc.wg.Add(1)
	go lc.maintenanceLoop()

	logx.Infof("[LogCollector] started, retention=%dd", lc.retention)
}

// Stop 优雅停止
func (lc *LogCollector) Stop() {
	if lc.cancel == nil {
		return
	}
	lc.cancel()
	lc.wg.Wait()
	lc.mu.Lock()
	for name, w := range lc.writers {
		if err := w.file.Close(); err != nil {
			logx.Errorf("[LogCollector] failed to close writer on stop: %T", err)
		}
		delete(lc.writers, name)
	}
	lc.mu.Unlock()
	if lc.cli != nil {
		_ = lc.cli.Close()
	}
	logx.Infof("[LogCollector] stopped")
}

// discoverLoop 定期发现 cscan 容器,为新容器启动 tail
func (lc *LogCollector) discoverLoop() {
	defer lc.wg.Done()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	// 立即执行一次
	lc.discoverAndTail()

	for {
		select {
		case <-lc.ctx.Done():
			return
		case <-ticker.C:
			lc.discoverAndTail()
		}
	}
}

func (lc *LogCollector) discoverAndTail() {
	// 修复 D8：超时由 5s 提到 20s。docker daemon 高负载时 ContainerList 偶发
	// >5s，原超时会导致每次 15s 轮询都打一条 error，刷屏且无意义。
	ctx, cancel := context.WithTimeout(lc.ctx, 20*time.Second)
	defer cancel()

	list, err := lc.cli.ContainerList(ctx, container.ListOptions{All: false})
	if err != nil {
		// 修复 D8：对错误做节流 + 退避提示，连续失败时每 30s 仅记录一次，
		// 避免 docker.sock 抖动时 error 刷屏。
		lc.discoverFails++
		if time.Since(lc.lastDiscoverErr) > 30*time.Second {
			if lc.discoverFails > 3 {
				logx.Errorf("[LogCollector] list containers failed %d times (throttled)", lc.discoverFails)
			} else {
				logx.Error("[LogCollector] list containers failed")
			}
			lc.lastDiscoverErr = time.Now()
		}
		return
	}
	// 成功则重置失败计数
	lc.discoverFails = 0

	// 使用实际容器名分别记录副本的位置，只有展示时才合并同一服务。
	running := make(map[string]string, len(list))
	for _, c := range list {
		if len(c.Names) == 0 || c.ID == "" || c.State != "running" {
			continue
		}
		name := strings.TrimPrefix(c.Names[0], "/")
		if !allowedLogSource(normalizeContainerName(name), c.Image, lc.prefix, lc.registry, lc.extraNames) {
			continue
		}
		running[name] = c.ID
	}
	lc.mu.Lock()
	defer lc.mu.Unlock()
	if lc.ctx.Err() != nil {
		return
	}
	for name, active := range lc.followers {
		if running[name] != active.id {
			active.cancel()
		}
	}
	for name, id := range running {
		if _, ok := lc.followers[name]; ok {
			continue
		}
		ctx, cancel := context.WithCancel(lc.ctx)
		// 在请求日志之前占位，避免 Docker 响应慢时下一轮重复启动。
		lc.followers[name] = logFollower{id: id, cancel: cancel}
		lc.wg.Add(1)
		go lc.tailContainer(ctx, name, id)
	}
}

// EOF 和删除都结束本次跟随。临时故障由下一次成功发现运行中容器时重连，
// 不对已停止的来源盲目重放历史。
func (lc *LogCollector) tailContainer(ctx context.Context, name, id string) {
	defer lc.wg.Done()
	defer func() {
		lc.mu.Lock()
		defer lc.mu.Unlock()
		lc.followers[name].cancel()
		delete(lc.followers, name)
		if w := lc.writers[name]; w != nil {
			if err := w.file.Close(); err != nil {
				logx.Errorf("[LogCollector] close %s failed", name)
			}
			delete(lc.writers, name)
		}
	}()
	if err := lc.streamToFile(ctx, name, id); err != nil && ctx.Err() == nil && !errdefs.IsNotFound(err) {
		logx.Errorf("[LogCollector] tail %s interrupted, waiting for next discovery", name)
	}
}

func (lc *LogCollector) streamToFile(ctx context.Context, name, id string) error {
	pos, err := lc.lastPosition(name)
	if err != nil {
		return err
	}
	opts := container.LogsOptions{ShowStdout: true, ShowStderr: true, Follow: true, Tail: "10000", Timestamps: true}
	if !pos.timestamp.IsZero() {
		opts.Since = pos.timestamp.UTC().Format(time.RFC3339Nano)
		opts.Tail = "all"
	}
	reader, err := lc.cli.ContainerLogs(ctx, id, opts)
	if err != nil {
		return err
	}
	save := func(line ContainerLogLine) error {
		timestamp, err := time.Parse(time.RFC3339Nano, line.TS)
		if err != nil {
			return fmt.Errorf("missing Docker timestamp")
		}
		if timestamp.Before(pos.timestamp) {
			return nil
		}
		if timestamp.Equal(pos.timestamp) && pos.count > 0 {
			pos.count--
			return nil
		}
		return lc.appendLog(name, timestamp, line.Stream, line.Line)
	}
	out := &lineWriter{stream: "stdout", onLine: save}
	errOut := &lineWriter{stream: "stderr", onLine: save}
	return consumeLogStream(reader, out, errOut)
}

var logZone = func() *time.Location {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		return time.FixedZone("CST", 8*3600)
	}
	return loc
}()

func (lc *LogCollector) appendLog(name string, ts time.Time, stream, body string) error {
	event := ts.In(logZone)
	date := event.Format(time.DateOnly)
	entry := event.Format(time.RFC3339Nano) + " [" + stream + "] " + logprivacy.Text(body) + "\n"
	lc.mu.Lock()
	defer lc.mu.Unlock()
	w := lc.writers[name]
	if w == nil || w.date != date || (w.size > 0 && w.size+int64(len(entry)) > lc.maxFileSize) {
		if w != nil {
			delete(lc.writers, name)
			if err := w.file.Close(); err != nil {
				return err
			}
		}
		dir := filepath.Join(lc.logDir, date)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return err
		}
		seq := 0
		var size int64
		if w != nil && w.date == date {
			seq = w.seq + 1
		} else {
			parts, err := listLogParts(dir)
			if err != nil {
				return err
			}
			for _, part := range parts {
				if part.source == name {
					seq, size = part.seq, part.size
				}
			}
			if size > 0 && size+int64(len(entry)) > lc.maxFileSize {
				seq++
				size = 0
			}
		}
		fname := sanitizeFilename(name)
		if seq > 0 {
			fname += fmt.Sprintf(".%d", seq)
			if size == 0 {
				logx.Infof("[LogCollector] rotated %s on %s to part %d", name, date, seq)
			}
		}
		f, err := os.OpenFile(filepath.Join(dir, fname+".log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		w = &dayWriter{file: f, date: date, seq: seq, size: size, name: name}
		lc.writers[name] = w
	}
	n, err := w.file.WriteString(entry)
	w.size += int64(n)
	return err
}

// maintenanceLoop 每小时执行清理
func (lc *LogCollector) maintenanceLoop() {
	defer lc.wg.Done()
	ticker := time.NewTicker(1 * time.Hour)
	defer ticker.Stop()

	for {
		select {
		case <-lc.ctx.Done():
			return
		case <-ticker.C:
			lc.cleanup()
		}
	}
}

// cleanup 删除超过保留天数的日志目录
func (lc *LogCollector) cleanup() {
	root, err := os.OpenRoot(lc.logDir)
	if err != nil {
		return
	}
	defer root.Close()
	cutoff := time.Now().In(logZone).AddDate(0, 0, -lc.retention).Format(time.DateOnly)
	dates, err := lc.ListDates()
	if err != nil {
		logx.Errorf("[LogCollector] list log directories failed: %v", err)
		return
	}
	for _, date := range dates {
		if date >= cutoff {
			continue
		}
		entries, err := fs.ReadDir(root.FS(), date)
		if err != nil {
			logx.Errorf("[LogCollector] read old log dir %s: %v", date, err)
			continue
		}
		empty := true
		for _, e := range entries {
			if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".log") {
				empty = false
				continue
			}
			if err := root.Remove(filepath.Join(date, e.Name())); err != nil {
				empty = false
				logx.Errorf("[LogCollector] remove old log: %v", err)
			}
		}
		if empty {
			if err := root.Remove(date); err != nil {
				logx.Errorf("[LogCollector] remove empty directory %s: %v", date, err)
			}
		}
	}
}

// ==================== 读取接口 ====================

// ListDates 返回有日志的日期列表(降序)
func (lc *LogCollector) ListDates() ([]string, error) {
	entries, err := os.ReadDir(lc.logDir)
	if err != nil {
		return nil, err
	}
	dates := make([]string, 0)
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if _, err := time.Parse(time.DateOnly, e.Name()); err == nil {
			dates = append(dates, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(dates)))
	return dates, nil
}

// ==================== 工具函数 ====================

func sanitizeFilename(name string) string {
	r := strings.NewReplacer("/", "_", "\\", "_", ":", "_", "*", "_", "?", "_", "\"", "_", "<", "_", ">", "_", "|", "_")
	return r.Replace(name)
}
