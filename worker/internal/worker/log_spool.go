package worker

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"go.mongodb.org/mongo-driver/bson"
)

const (
	spoolExt = ".log"
	// spoolMaxRecord 单条记录的长度上限，超过说明分段已损坏。
	spoolMaxRecord = 16 << 20
	spoolReadBytes = 1 << 20
)

// errCorruptSegment 表示分段内容损坏、无法继续读取。只有这种错误才丢弃分段；
// 打开/读取的临时错误（如文件句柄耗尽）必须重试，绝不能据此删除尚未上传的日志。
var errCorruptSegment = errors.New("log segment corrupt")

// spoolLimits 本地日志空间上限。接近上限时先舍弃 DEBUG，再舍弃 INFO，最后才舍弃告警和错误。
type spoolLimits struct {
	segment, debug, info, all int64
}

var defaultSpoolLimits = spoolLimits{segment: 4 << 20, debug: 192 << 20, info: 256 << 20, all: 320 << 20}

// logSpool 是本地日志分段队列：写入方追加到最新分段，上传方从最旧的分段读取，整段上传后删除。
// 写入即进入系统缓存，进程被强制终止也不会丢失。
type logSpool struct {
	dir    string
	limits spoolLimits

	mu     sync.Mutex
	file   *os.File // 正在追加的分段
	seq    int      // 正在追加的分段序号
	size   int64    // 正在追加的分段大小
	total  int64    // 全部分段大小
	oldest int      // 最旧的分段序号
	closed bool     // close 后拒绝写入，避免重建已被删除的分段

	// 仅由上传协程访问
	offset  int64 // 最旧分段中已上传的位置
	pending int64 // 上次 next 返回的字节数，commit 后计入 offset
}

func segmentPath(dir string, seq int) string {
	return filepath.Join(dir, fmt.Sprintf("%08d%s", seq, spoolExt))
}

// openLogSpool 打开目录中已有的分段，新记录写入新的分段。
func openLogSpool(dir string, limits spoolLimits) (*logSpool, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	s := &logSpool{dir: dir, limits: limits}
	var seqs []int
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), spoolExt)
		seq, err := strconv.Atoi(name)
		if !ok || err != nil {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return nil, err
		}
		seqs = append(seqs, seq)
		s.total += info.Size()
	}
	if len(seqs) > 0 {
		s.oldest, s.seq = slices.Min(seqs), slices.Max(seqs)
	}
	s.seq++
	if len(seqs) == 0 {
		s.oldest = s.seq
	}
	return s, nil
}

// admits 判断当前占用下是否还保存该级别的日志。
func (s *logSpool) admits(level string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch level {
	case LevelWarn, LevelError:
		return s.total < s.limits.all
	case LevelDebug:
		return s.total < s.limits.debug
	default:
		return s.total < s.limits.info
	}
}

func (s *logSpool) append(record []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("log spool closed")
	}
	if s.file != nil && s.size+int64(len(record)) > s.limits.segment {
		err := s.file.Close()
		s.file = nil
		s.seq++
		if err != nil {
			return err
		}
	}
	if s.file == nil {
		file, err := os.OpenFile(segmentPath(s.dir, s.seq), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		s.file, s.size = file, 0
	}
	n, err := s.file.Write(record)
	s.size += int64(n)
	s.total += int64(n)
	if err != nil && n > 0 {
		// 只写入了半条记录会使该分段之后的内容无法读取，换新分段继续；
		// 一个字节都没写入时不换段，避免数据库长时间不可用时堆积大量空分段。
		_ = s.file.Close()
		s.file = nil
		s.seq++
	}
	return err
}

// next 返回最旧的一批未上传记录，没有时返回空。同一批在 commit 之前会重复返回。
func (s *logSpool) next(limit int) ([]bson.Raw, error) {
	for {
		s.mu.Lock()
		seq, active, end := s.oldest, s.oldest == s.seq, int64(math.MaxInt64)
		if active {
			end = s.size
			if s.file == nil {
				end = 0
			}
		}
		s.mu.Unlock()
		if s.offset >= end {
			return nil, nil
		}
		records, size, err := readSegment(segmentPath(s.dir, seq), s.offset, end, limit)
		if len(records) > 0 {
			s.pending = size
			return records, nil
		}
		// 临时的打开/读取错误（如文件句柄耗尽）必须重试，绝不能删除尚未上传的日志，
		// 否则一次抖动就会连锁删掉整段。只有确实损坏或已读完的已结束分段才丢弃。
		if err != nil && !errors.Is(err, errCorruptSegment) {
			return nil, err
		}
		if active {
			if err == nil {
				return nil, nil // 活动分段暂无新内容。
			}
			// 活动分段损坏：封存为已结束分段，随后在下方按已结束分段丢弃一次，
			// 否则会不停重读同一处损坏、陷入死循环。
			s.sealActive(seq)
		}
		if removeErr := s.dropOldest(); removeErr != nil {
			return nil, removeErr
		}
		if err != nil {
			// 损坏分段已丢弃，向上层返回一次以便记录缺口，其后不会再读到它。
			return nil, err
		}
	}
}

// sealActive 封存正在追加的分段，使其变为已结束分段（随后可被丢弃）。仅当它仍是
// 活动分段时才操作，避免与并发追加互相干扰。
func (s *logSpool) sealActive(seq int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seq != seq {
		return // 期间 append 已换段，原分段已是已结束分段，会按已结束分段丢弃，无需封存。
	}
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	s.seq++
}

func (s *logSpool) commit() {
	s.offset += s.pending
	s.pending = 0
}

func (s *logSpool) dropOldest() error {
	path := segmentPath(s.dir, s.oldest)
	info, err := os.Stat(path)
	if err == nil {
		err = os.Remove(path)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if info != nil {
		s.total -= info.Size()
	}
	s.oldest++
	s.offset, s.pending = 0, 0
	return nil
}

// close 停止写入并返回是否已全部上传。
func (s *logSpool) close() (drained bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	drained = s.oldest == s.seq && (s.file == nil || s.offset >= s.size)
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
		s.seq++
	}
	return drained
}

// readSegment 读取 [offset, end) 内至多 limit 条完整记录。每条记录是一个 BSON 文档，自带长度。
func readSegment(path string, offset, end int64, limit int) (records []bson.Raw, size int64, err error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()

	buffer := make([]byte, min(spoolReadBytes, end-offset))
	n, err := file.ReadAt(buffer, offset)
	if err != nil && err != io.EOF {
		return nil, 0, err
	}
	buffer = buffer[:n]
	for len(records) < limit && len(buffer) >= 4 {
		length := int(binary.LittleEndian.Uint32(buffer))
		if length < 5 || length > spoolMaxRecord {
			return records, size, fmt.Errorf("%w: %s 在 %d 处", errCorruptSegment, filepath.Base(path), offset+size)
		}
		if length > len(buffer) {
			if len(records) > 0 {
				break
			}
			// 单条记录大于读取块。
			buffer = make([]byte, length)
			if n, err := file.ReadAt(buffer, offset); n < length {
				if err == io.EOF {
					err = nil
				}
				return nil, 0, err
			}
		}
		records = append(records, bson.Raw(buffer[:length:length]))
		buffer = buffer[length:]
		size += int64(length)
	}
	return records, size, nil
}
