package worker

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cscan/internal/logprivacy"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

func quietConsole(t *testing.T) {
	previous := logx.Reset()
	logx.SetWriter(logx.NewWriter(io.Discard))
	t.Cleanup(func() { logx.SetWriter(previous) })
}

func openTestLogger(t *testing.T, db *mongo.Database, root string) *MongoLogger {
	t.Helper()
	run, err := OpenRunDir(root)
	require.NoError(t, err)
	logger, err := NewMongoLogger(db, "node", run)
	require.NoError(t, err)
	t.Cleanup(logger.Close)
	return logger
}

// 原实现在此负载下会丢弃八成以上日志，包括 ERROR。
func TestLogBurstIsComplete(t *testing.T) {
	quietConsole(t)
	fake, db := newFakeMongo(t, 30*time.Millisecond)
	logger := openTestLogger(t, db, t.TempDir())
	const writers, each = 5, 4000
	var wg sync.WaitGroup
	for writer := range writers {
		wg.Go(func() {
			for i := range each {
				logger.Write(LevelDebug, "task", fmt.Sprintf("%d/%d", writer, i))
			}
		})
	}
	wg.Wait()
	require.Eventually(t, func() bool { return len(fake.logs()) == writers*each }, 20*time.Second, 50*time.Millisecond)
	require.Zero(t, fake.repeated)
}

// 数据库中断期间日志留在本地，恢复后补齐；写入结果不明的批次重传时不产生重复。
func TestLogOutageIsRecovered(t *testing.T) {
	quietConsole(t)
	fake, db := newFakeMongo(t, 0)
	logger := openTestLogger(t, db, t.TempDir())
	for i := range 300 {
		if i == 50 {
			fake.down.Store(true)
		}
		logger.Write(LevelInfo, "task", fmt.Sprintf("line %03d", i))
		time.Sleep(2 * time.Millisecond)
	}
	require.Less(t, len(fake.logs()), 300)
	fake.down.Store(false)
	require.Eventually(t, func() bool { return len(fake.logs()) == 300 }, 10*time.Second, 50*time.Millisecond)
	for i, doc := range fake.logs() {
		require.Equal(t, fmt.Sprintf("line %03d", i), doc.Msg)
	}
}

func TestLogsSurviveUnreachableDatabaseAcrossRestart(t *testing.T) {
	quietConsole(t)
	fake, db := newFakeMongo(t, 0)
	root := t.TempDir()
	fake.down.Store(true)
	first := openTestLogger(t, db, root)
	first.Write(LevelError, "task", "before restart")
	first.Close()
	require.Empty(t, fake.logs())

	fake.down.Store(false)
	second := openTestLogger(t, db, root)
	require.Eventually(t, func() bool { return len(fake.logs()) == 1 }, 5*time.Second, 20*time.Millisecond)
	require.Equal(t, "before restart", fake.logs()[0].Msg, "有序退出不应报告为崩溃")
	second.Close()
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	require.Empty(t, entries, "日志全部上传后应清理运行目录")
}

func TestLogSpaceLimitKeepsErrorsAndReportsGap(t *testing.T) {
	quietConsole(t)
	fake, db := newFakeMongo(t, 0)
	fake.down.Store(true)
	logger := openTestLogger(t, db, t.TempDir())
	logger.spool.limits = spoolLimits{segment: 4 << 10, debug: 16 << 10, info: 24 << 10, all: 64 << 10}
	for i := range 400 {
		logger.Write(LevelDebug, "task", fmt.Sprintf("debug %d", i))
	}
	for i := range 20 {
		logger.Write(LevelError, "task", fmt.Sprintf("error %d", i))
	}
	fake.down.Store(false)
	require.Eventually(t, func() bool {
		for _, doc := range fake.logs() {
			if strings.Contains(doc.Msg, "条日志：本地日志空间不足") {
				return doc.TaskId == "task" && doc.Level == LevelWarn
			}
		}
		return false
	}, 10*time.Second, 50*time.Millisecond)
	errors := 0
	for _, doc := range fake.logs() {
		if doc.Level == LevelError {
			errors++
		}
	}
	require.Equal(t, 20, errors)
}

const crashModeEnv = "CSCAN_CRASH_MODE"

// Only the subprocess writes crash evidence. The parent owns both assertions.
func runCrashingWorker(t *testing.T, mode, root string) {
	t.Helper()
	require.Contains(t, []string{"panic", "kill"}, mode)
	require.NotEmpty(t, root)
	run, err := OpenRunDir(root)
	require.NoError(t, err)
	require.NoError(t, run.MarkStarted())
	run.trackTask("main-3", true)
	spool, err := openLogSpool(run.path, defaultSpoolLimits)
	require.NoError(t, err)
	logger := &MongoLogger{workerName: "node", run: run, spool: spool, wake: make(chan struct{}, 1), dropped: map[string]*logGap{}}
	for i := range 100 {
		logger.Write(LevelInfo, "main", fmt.Sprintf("before exit %02d", i))
	}
	if mode == "panic" {
		go func() { panic("synthetic failure") }()
	}
	fmt.Println("ready")
	time.Sleep(time.Minute)
}

func TestAbnormalExitIsReportedAfterRestart(t *testing.T) {
	if mode := os.Getenv(crashModeEnv); mode != "" {
		runCrashingWorker(t, mode, os.Getenv("CSCAN_CRASH_ROOT"))
		return
	}
	quietConsole(t)
	for _, tc := range []struct{ mode, reason string }{
		{"panic", "panic: synthetic failure"},
		{"kill", crashKilled},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			root := t.TempDir()
			cmd := exec.Command(os.Args[0], "-test.run", "^TestAbnormalExitIsReportedAfterRestart$")
			cmd.Env = append(os.Environ(), crashModeEnv+"="+tc.mode, "CSCAN_CRASH_ROOT="+root)
			stdout, err := cmd.StdoutPipe()
			require.NoError(t, err)
			require.NoError(t, cmd.Start())
			ready := make([]byte, 5)
			_, _ = io.ReadFull(stdout, ready)
			if tc.mode == "kill" {
				require.NoError(t, cmd.Process.Kill())
			}
			require.Error(t, cmd.Wait())

			fake, db := newFakeMongo(t, 0)
			logger := openTestLogger(t, db, root)
			require.Eventually(t, func() bool { return len(fake.logs()) >= 102 }, 10*time.Second, 20*time.Millisecond)
			logger.Close()

			var node, task []string
			lines := 0
			for _, doc := range fake.logs() {
				switch {
				case strings.HasPrefix(doc.Msg, "before exit"):
					require.Empty(t, doc.Incident)
					lines++
				case doc.TaskId == "":
					require.Equal(t, "crash", doc.Incident)
					node = append(node, doc.Msg)
				default:
					require.Equal(t, "crash", doc.Incident)
					require.Equal(t, "main", doc.TaskId)
					task = append(task, doc.Msg)
				}
			}
			require.Equal(t, 100, lines, "退出前的日志必须完整")
			require.Contains(t, node[0], tc.reason)
			require.Len(t, task, 1)
			require.Contains(t, task[0], "[Sub-3] 执行节点异常退出")
			if tc.mode == "panic" {
				require.Contains(t, strings.Join(node, "\n"), "runCrashingWorker.func1")
			}
			entries, err := os.ReadDir(root)
			require.NoError(t, err)
			require.Empty(t, entries)
		})
	}
}

// 仍在运行的进程的目录不能被其他进程接管。
func TestRunningNodeIsNotAdopted(t *testing.T) {
	root := t.TempDir()
	alive, err := OpenRunDir(root)
	require.NoError(t, err)
	require.NoError(t, alive.MarkStarted())
	other, err := OpenRunDir(root)
	require.NoError(t, err)
	require.Empty(t, other.leftovers())
	alive.finish(true)
	other.finish(true)
}

func TestLogSpoolSkipsTornRecord(t *testing.T) {
	dir := t.TempDir()
	record := func(text string) []byte {
		data, err := bson.Marshal(bson.M{"msg": text})
		require.NoError(t, err)
		return data
	}
	spool, err := openLogSpool(dir, spoolLimits{segment: 1 << 20, debug: 1 << 20, info: 1 << 20, all: 1 << 20})
	require.NoError(t, err)
	require.NoError(t, spool.append(record("complete")))
	require.False(t, spool.close())
	// 进程在写入中途被终止。
	file, err := os.OpenFile(filepath.Join(dir, "00000001.log"), os.O_APPEND|os.O_WRONLY, 0)
	require.NoError(t, err)
	torn := record("torn")
	_, err = file.Write(torn[:len(torn)-3])
	require.NoError(t, err)
	require.NoError(t, file.Close())

	reopened, err := openLogSpool(dir, spool.limits)
	require.NoError(t, err)
	require.NoError(t, reopened.append(record("next run")))
	var got []string
	for {
		records, err := reopened.next(1)
		require.NoError(t, err)
		if len(records) == 0 {
			break
		}
		got = append(got, records[0].Lookup("msg").StringValue())
		reopened.commit()
	}
	require.Equal(t, []string{"complete", "next run"}, got)
	require.True(t, reopened.close())
}

// 临时读错误（非损坏）绝不能删除未上传的分段，否则一次抖动会连锁丢失日志。
func TestLogSpoolKeepsSegmentOnTransientReadError(t *testing.T) {
	dir := t.TempDir()
	rec, err := bson.Marshal(bson.M{"msg": "kept"})
	require.NoError(t, err)
	spool, err := openLogSpool(dir, defaultSpoolLimits)
	require.NoError(t, err)
	require.NoError(t, spool.append(rec))
	require.False(t, spool.close()) // 结束该分段但不读取

	// 把已结束的分段替换为同名目录，制造非“文件不存在”的临时读错误。
	seg := segmentPath(dir, 1)
	require.NoError(t, os.Remove(seg))
	require.NoError(t, os.Mkdir(seg, 0o700))

	reopened, err := openLogSpool(dir, defaultSpoolLimits)
	require.NoError(t, err)
	_, err = reopened.next(10)
	require.Error(t, err, "临时读错误应返回错误并重试")
	require.NotErrorIs(t, err, errCorruptSegment)
	info, statErr := os.Stat(seg)
	require.NoError(t, statErr)
	require.True(t, info.IsDir(), "分段不能被删除，数据必须保留以便重试")
}

// 有序停机一开始就清除运行标记：即使收尾上传因数据库挂起而超时被杀，也不被下次启动误判为崩溃。
func TestPlannedStopNotReportedAsCrashWhenKilledDuringClose(t *testing.T) {
	root := t.TempDir()
	stopping, err := OpenRunDir(root)
	require.NoError(t, err)
	require.NoError(t, stopping.MarkStarted())
	stopping.trackTask("main-1", true)

	// 模拟 Close 开头：先清运行标记，随后进程在收尾上传途中被杀（未执行 finish）。
	stopping.clearStarted()
	require.NoError(t, stopping.lock.Close()) // 进程退出时系统释放锁

	adopter, err := OpenRunDir(root)
	require.NoError(t, err)
	t.Cleanup(func() { adopter.finish(true) })
	leftovers := adopter.leftovers()
	require.Len(t, leftovers, 1)
	require.Nil(t, leftovers[0].crashReport(), "有序停机即使被杀也不应报告为崩溃")
	for _, left := range leftovers {
		left.discard(true)
	}
}

// 只检查暂存的记录，不启动数据库或节点。
func TestMongoLogPrivacy(t *testing.T) {
	const marker = "synthetic-private-log-marker"
	run, err := OpenRunDir(t.TempDir())
	require.NoError(t, err)
	spool, err := openLogSpool(run.path, defaultSpoolLimits)
	require.NoError(t, err)
	t.Cleanup(func() { run.finish(spool.close()) })
	sink := &MongoLogger{workerName: "fixture", run: run, spool: spool, wake: make(chan struct{}, 1)}
	sink.Write("error", "fixture-id", "client_secret="+marker)
	sink.WriteEvent("info", "fixture-id", "ordinary message", EventPhaseComplete, "complete", "ok", map[string]any{
		"status":       "Set-Cookie: id=" + marker,
		"reason_codes": []string{"valid", "Authorization: Bearer " + marker},
		"succeeded":    1,
	})
	// 崩溃原因被整行隐藏时，仍可单独筛出异常退出记录。
	require.True(t, sink.writeCrash(&crashReport{Time: time.Now(), Reason: "client_secret=" + marker}))
	records, err := spool.next(10)
	require.NoError(t, err)
	require.Len(t, records, 3)
	for _, record := range records {
		require.NotContains(t, string(record), marker)
	}
	require.Zero(t, records[0].Lookup("incident").Type)
	require.Zero(t, records[1].Lookup("incident").Type)
	require.Equal(t, "crash", records[2].Lookup("incident").StringValue())
	require.Equal(t, logprivacy.Omitted, records[2].Lookup("msg").StringValue())
	require.Zero(t, records[2].Lookup("event").Type)
	var first, second mongoLogDoc
	require.NoError(t, bson.Unmarshal(records[0], &first))
	require.NoError(t, bson.Unmarshal(records[1], &second))
	require.Equal(t, logprivacy.Omitted, first.Msg)
	require.Equal(t, "fixture-id", first.TaskId)
	require.Equal(t, "ordinary message", second.Msg)
	require.Equal(t, EventPhaseComplete, second.Event)
	require.EqualValues(t, 1, second.Fields["succeeded"])
	require.Equal(t, first.Seq+1, second.Seq)
	require.NotEqual(t, first.Id, second.Id)
}

func TestMongoLogConcurrentRename(t *testing.T) {
	spool, err := openLogSpool(t.TempDir(), defaultSpoolLimits)
	require.NoError(t, err)
	defer spool.close()
	logger := &MongoLogger{workerName: "initial", spool: spool, dropped: make(map[string]*logGap)}
	const count = 128
	var wg sync.WaitGroup
	wg.Go(func() {
		for range count {
			logger.SetWorkerName("renamed-node")
			logger.SetWorkerName("initial")
		}
	})
	wg.Go(func() {
		for range count {
			logger.Write(LevelInfo, "", "ordinary message")
		}
	})
	wg.Wait()
	logger.SetWorkerName("final")
	logger.Write(LevelInfo, "", "last message")
	records, err := spool.next(count + 1)
	require.NoError(t, err)
	require.Len(t, records, count+1)
	for _, record := range records[:count] {
		require.Contains(t, []string{"initial", "renamed-node"}, record.Lookup("worker").StringValue())
	}
	require.Equal(t, "final", records[count].Lookup("worker").StringValue())
}

// 活动分段损坏时必须封存并只丢弃一次，不能不停重读同一处而陷入死循环。
func TestLogSpoolSealsCorruptActiveSegment(t *testing.T) {
	dir := t.TempDir()
	rec, err := bson.Marshal(bson.M{"msg": "valid"})
	require.NoError(t, err)
	spool, err := openLogSpool(dir, spoolLimits{segment: 1 << 20, debug: 1 << 20, info: 1 << 20, all: 1 << 20})
	require.NoError(t, err)
	require.NoError(t, spool.append(rec))
	// 向仍在追加的活动分段写入一个长度前缀超限的"记录"，制造活动分段损坏。
	bad := make([]byte, 8)
	binary.LittleEndian.PutUint32(bad, uint32(spoolMaxRecord+1))
	require.NoError(t, spool.append(bad))

	var msgs []string
	corruptions := 0
	for iter := 0; iter < 100; iter++ {
		records, err := spool.next(10)
		if errors.Is(err, errCorruptSegment) {
			corruptions++
			continue
		}
		require.NoError(t, err)
		if len(records) == 0 {
			break // 读完，未陷入死循环
		}
		for _, r := range records {
			msgs = append(msgs, r.Lookup("msg").StringValue())
		}
		spool.commit()
	}
	require.Equal(t, []string{"valid"}, msgs, "损坏点之前的完整记录必须先返回")
	require.Equal(t, 1, corruptions, "活动分段损坏只应上报一次且不死循环")
}

// 缺口记录自身写失败（本地空间仍不足）时，必须保留原累计计数，不退化成 1 条。
func TestDroppedGapCountSurvivesFailedReport(t *testing.T) {
	quietConsole(t)
	run, err := OpenRunDir(t.TempDir())
	require.NoError(t, err)
	spool, err := openLogSpool(run.path, defaultSpoolLimits)
	require.NoError(t, err)
	t.Cleanup(func() { run.finish(spool.close()) })
	m := &MongoLogger{workerName: "node", run: run, spool: spool, wake: make(chan struct{}, 1), dropped: map[string]*logGap{}}

	now := time.Now()
	for range 7 {
		m.countDropped("task", now)
	}
	require.Equal(t, 7, m.dropped["task"].count)

	spool.close()         // 关闭后 append 失败，模拟缺口记录写不进去
	m.reportDropped(true) // 强制上报也无法落盘
	require.Equal(t, 7, m.dropped["task"].count, "缺口记录写失败时累计计数必须保留，不退化成 1")
}

// 损坏只在整批提交成功后标记；数据库不可用期间的重试不得提前标记。
func TestBadRecordMarkedCorruptOnlyOnCommit(t *testing.T) {
	quietConsole(t)
	fake, db := newFakeMongo(t, 0)
	run, err := OpenRunDir(t.TempDir())
	require.NoError(t, err)
	spool, err := openLogSpool(run.path, defaultSpoolLimits)
	require.NoError(t, err)
	t.Cleanup(func() { run.finish(spool.close()) })
	m := &MongoLogger{coll: db.Collection("worker_log"), workerName: "node", run: run, spool: spool, wake: make(chan struct{}, 1), dropped: map[string]*logGap{}}

	good, err := bson.Marshal(bson.M{"msg": "good"})
	require.NoError(t, err)
	bad := make([]byte, 16) // 长度合法但内容非法，Validate 失败
	binary.LittleEndian.PutUint32(bad, 16)
	for i := 4; i < 16; i++ {
		bad[i] = 0xFF
	}
	require.Error(t, bson.Raw(bad).Validate())
	batch := []bson.Raw{bson.Raw(bad), bson.Raw(good)}

	fake.down.Store(true)
	require.Error(t, m.upload(context.Background(), batch), "数据库不可用时整批应失败")
	require.False(t, m.corrupt, "未提交成功前不得标记损坏")

	fake.down.Store(false)
	require.NoError(t, m.upload(context.Background(), batch))
	require.True(t, m.corrupt, "提交成功后方标记损坏")
}

// writeCrash 未能全部落盘时，接管者必须保留崩溃证据与目录，待下次重试，不得随 discard 删除。
func TestCrashEvidenceKeptWhenReportFails(t *testing.T) {
	quietConsole(t)
	fake, db := newFakeMongo(t, 0)
	root := t.TempDir()

	dead, err := OpenRunDir(root)
	require.NoError(t, err)
	require.NoError(t, dead.MarkStarted())
	dead.trackTask("main-1", true)
	require.NoError(t, os.WriteFile(filepath.Join(dead.path, runCrashName), []byte("panic: boom\nstack"), 0o600))
	require.NoError(t, dead.lock.Close()) // 进程退出释放锁

	adopter, err := OpenRunDir(root)
	require.NoError(t, err)
	spool, err := openLogSpool(adopter.path, defaultSpoolLimits)
	require.NoError(t, err)
	spool.close() // 本进程 spool 关闭 → writeCrash 落盘失败
	m := &MongoLogger{coll: db.Collection("worker_log"), workerName: "node", run: adopter, spool: spool, wake: make(chan struct{}, 1), dropped: map[string]*logGap{}}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	t.Cleanup(func() { m.cancel(); adopter.finish(true) })

	m.adoptLeftovers()

	_, statErr := os.Stat(filepath.Join(dead.path, runCrashName))
	require.NoError(t, statErr, "崩溃未上报成功时证据必须保留")
	require.Empty(t, fake.logs(), "spool 关闭时不应上报任何日志")
}

// 单个遗留目录崩溃上报失败，不得连累其他遗留目录的日志上传（数据库正常时仍应全部传完）。
func TestOtherLeftoversUploadWhenOneCrashReportFails(t *testing.T) {
	quietConsole(t)
	fake, db := newFakeMongo(t, 0)
	root := t.TempDir()
	for n := range 3 {
		dead, err := OpenRunDir(root)
		require.NoError(t, err)
		require.NoError(t, dead.MarkStarted())
		sp, err := openLogSpool(dead.path, defaultSpoolLimits)
		require.NoError(t, err)
		rec, err := bson.Marshal(bson.M{"msg": fmt.Sprintf("left %d", n)})
		require.NoError(t, err)
		require.NoError(t, sp.append(rec))
		require.False(t, sp.close())
		require.NoError(t, os.WriteFile(filepath.Join(dead.path, runCrashName), []byte("panic: boom"), 0o600))
		require.NoError(t, dead.lock.Close())
	}

	adopter, err := OpenRunDir(root)
	require.NoError(t, err)
	spool, err := openLogSpool(adopter.path, defaultSpoolLimits)
	require.NoError(t, err)
	spool.close() // 接管者 spool 关闭 → 所有 writeCrash 落盘失败，但数据库正常、分段仍应上传
	m := &MongoLogger{coll: db.Collection("worker_log"), workerName: "node", run: adopter, spool: spool, wake: make(chan struct{}, 1), dropped: map[string]*logGap{}}
	m.ctx, m.cancel = context.WithCancel(context.Background())
	t.Cleanup(func() { m.cancel(); adopter.finish(true) })

	m.adoptLeftovers()

	msgs := map[string]bool{}
	for _, d := range fake.logs() {
		msgs[d.Msg] = true
	}
	require.True(t, msgs["left 0"] && msgs["left 1"] && msgs["left 2"], "崩溃上报失败不应连累其他遗留目录，三段日志都应上传")
}

// 分段损坏的缺口以 ERROR 级、"部分日志无法恢复"上报，不得与"空间不足"混淆。
func TestCorruptSegmentReportedDistinctly(t *testing.T) {
	quietConsole(t)
	fake, db := newFakeMongo(t, 0)
	logger := openTestLogger(t, db, t.TempDir())
	logger.Write(LevelInfo, "task", "normal line")
	bad := make([]byte, 8)
	binary.LittleEndian.PutUint32(bad, uint32(spoolMaxRecord+1))
	require.NoError(t, logger.spool.append(bad))

	require.Eventually(t, func() bool {
		for _, d := range fake.logs() {
			if strings.Contains(d.Msg, "部分日志无法恢复") {
				return d.Incident == "gap" && d.Level == LevelError && !strings.Contains(d.Msg, "空间不足")
			}
		}
		return false
	}, 10*time.Second, 50*time.Millisecond)
}

// 关闭时仍超配额且数据库不可用：缺口记录必须随分段落盘、重启后补报，不随进程退出丢失。
func TestGapRecordSurvivesShutdownOverQuota(t *testing.T) {
	quietConsole(t)
	fake, db := newFakeMongo(t, 0)
	root := t.TempDir()
	fake.down.Store(true)
	first := openTestLogger(t, db, root)
	// 各级阈值一致：缺口记录（WARN）在关闭时同样超配额，只有 appendRecord 越过配额才能落盘。
	first.spool.limits = spoolLimits{segment: 4 << 10, debug: 16 << 10, info: 16 << 10, all: 16 << 10}
	for i := range 400 {
		first.Write(LevelDebug, "task", fmt.Sprintf("debug %d", i))
	}
	first.Close() // 数据库仍不可用、本地超配额

	fake.down.Store(false)
	second := openTestLogger(t, db, root)
	require.Eventually(t, func() bool {
		for _, d := range fake.logs() {
			if strings.Contains(d.Msg, "条日志：本地日志空间不足") {
				return d.Incident == "gap" && d.TaskId == "task" && d.Level == LevelWarn
			}
		}
		return false
	}, 10*time.Second, 50*time.Millisecond)
	second.Close()
}

// 超长正文按上限截断，避免被读取端当作损坏记录丢弃。
func TestLongLogMessageIsCapped(t *testing.T) {
	run, err := OpenRunDir(t.TempDir())
	require.NoError(t, err)
	spool, err := openLogSpool(run.path, defaultSpoolLimits)
	require.NoError(t, err)
	t.Cleanup(func() { run.finish(spool.close()) })
	m := &MongoLogger{workerName: "node", run: run, spool: spool, wake: make(chan struct{}, 1), dropped: map[string]*logGap{}}

	m.Write(LevelInfo, "task", strings.Repeat("A", maxLogMsgBytes+10000))
	records, err := spool.next(10)
	require.NoError(t, err)
	require.Len(t, records, 1)
	var doc mongoLogDoc
	require.NoError(t, bson.Unmarshal(records[0], &doc))
	require.True(t, strings.HasSuffix(doc.Msg, "...[truncated]"))
	require.LessOrEqual(t, len(doc.Msg), maxLogMsgBytes+len("...[truncated]"))
	require.Less(t, len(records[0]), spoolMaxRecord, "单条记录须远小于分段损坏判定上限")
}
