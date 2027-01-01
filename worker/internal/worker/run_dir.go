package worker

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	runLockName  = "lock"
	runCrashName = "crash"
	runTasksName = "tasks"
	// maxCrashOutput 上报的崩溃输出上限，完整内容在容器日志中。
	maxCrashOutput = 16 << 10

	crashKilled = "进程被系统强制终止，常见原因是内存不足、停机超时或主机断电"
)

// RunDir 是当前进程独占的运行目录，保存尚未上传的日志和崩溃现场。
// 进程存活期间持有目录锁，因此启动时能取得锁的其他目录都属于已经退出的进程。
type RunDir struct {
	path string
	lock *os.File

	mu    sync.Mutex
	tasks map[string]time.Time
}

// OpenRunDir 在 root 下创建运行目录，并让未捕获的异常同时写入其中。
func OpenRunDir(root string) (*RunDir, error) {
	path := filepath.Join(root, uuid.NewString())
	if err := os.MkdirAll(path, 0o750); err != nil {
		return nil, err
	}
	lock, err := lockFile(filepath.Join(path, runLockName))
	if err != nil {
		return nil, err
	}
	crash, err := os.OpenFile(filepath.Join(path, runCrashName), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		err = errors.Join(debug.SetCrashOutput(crash, debug.CrashOptions{}), crash.Close())
	}
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	return &RunDir{path: path, lock: lock}, nil
}

// MarkStarted 标记节点已开始工作。此后没有执行 finish 就消失，视为异常退出。
func (d *RunDir) MarkStarted() error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.tasks = make(map[string]time.Time)
	return d.saveTasks()
}

func (d *RunDir) trackTask(taskID string, running bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.tasks == nil {
		return
	}
	if running {
		d.tasks[taskID] = time.Now()
	} else {
		delete(d.tasks, taskID)
	}
	_ = d.saveTasks()
}

func (d *RunDir) saveTasks() error {
	data, err := json.Marshal(d.tasks)
	if err != nil {
		return err
	}
	// 先写临时文件再替换，进程中途终止时不会留下残缺内容。
	path := filepath.Join(d.path, runTasksName)
	if err := os.WriteFile(path+".tmp", data, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// clearStarted 在有序停机一开始就移除运行标记，并停止继续登记任务。
// 这样即便其后的收尾上传因数据库挂起而超时被杀，下一个进程也不会把本次有序停机误判为异常退出。
func (d *RunDir) clearStarted() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.tasks = nil
	_ = os.Remove(filepath.Join(d.path, runTasksName))
}

// clearCrashEvidence 删除遗留目录中的崩溃现场与任务清单，使同一次崩溃只被上报一次。
func (d *RunDir) clearCrashEvidence() {
	_ = os.Remove(filepath.Join(d.path, runCrashName))
	_ = os.Remove(filepath.Join(d.path, runTasksName))
}

// finish 标记进程有序退出；日志已全部上传时一并删除目录。
func (d *RunDir) finish(drained bool) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.tasks = nil
	_ = os.Remove(filepath.Join(d.path, runTasksName))
	_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
	if d.lock != nil {
		_ = d.lock.Close()
		d.lock = nil
	}
	if drained {
		_ = os.RemoveAll(d.path)
	}
}

// discard 清理遗留目录：全部处理完（日志传完且崩溃已上报）才删除整个目录，
// 否则保留目录供下次接管续传与重报。崩溃现场的删除交由 clearCrashEvidence 按上报结果决定。
func (d *RunDir) discard(done bool) {
	_ = d.lock.Close()
	if done {
		_ = os.RemoveAll(d.path)
	}
}

// crashReport 描述一次异常退出。
type crashReport struct {
	Time   time.Time
	Reason string
	Output string   // 异常输出，被系统终止时为空
	Tasks  []string // 当时在执行的任务
}

// leftovers 返回已退出进程留下的运行目录，并持有它们的锁。
func (d *RunDir) leftovers() []*RunDir {
	root := filepath.Dir(d.path)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var found []*RunDir
	for _, entry := range entries {
		path := filepath.Join(root, entry.Name())
		if !entry.IsDir() || path == d.path || uuid.Validate(entry.Name()) != nil {
			continue
		}
		if lock, err := lockFile(filepath.Join(path, runLockName)); err == nil {
			found = append(found, &RunDir{path: path, lock: lock})
		}
	}
	return found
}

// crashReport 读取遗留目录中的崩溃现场，有序退出时返回 nil。
func (d *RunDir) crashReport() *crashReport {
	output, _ := os.ReadFile(filepath.Join(d.path, runCrashName))
	tasksPath := filepath.Join(d.path, runTasksName)
	data, tasksErr := os.ReadFile(tasksPath)
	if len(output) == 0 && tasksErr != nil {
		return nil
	}
	report := &crashReport{Reason: crashKilled, Time: d.lastWrite()}
	if text := strings.TrimSpace(string(output)); text != "" {
		report.Reason, _, _ = strings.Cut(text, "\n")
		report.Output = text[:min(len(text), maxCrashOutput)]
	}
	var tasks map[string]time.Time
	if json.Unmarshal(data, &tasks) == nil {
		for id := range tasks {
			report.Tasks = append(report.Tasks, id)
		}
		sort.Strings(report.Tasks)
	}
	return report
}

// lastWrite 以目录中最后写入的文件时间近似进程退出的时间。
func (d *RunDir) lastWrite() time.Time {
	var latest time.Time
	entries, _ := os.ReadDir(d.path)
	for _, entry := range entries {
		if entry.Name() == runLockName {
			continue
		}
		if info, err := entry.Info(); err == nil && info.ModTime().After(latest) {
			latest = info.ModTime()
		}
	}
	return latest
}
