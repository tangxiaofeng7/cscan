package svc

import (
	"bufio"
	"bytes"
	"container/heap"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"cscan/internal/logprivacy"
)

type logPart struct {
	path, source string
	seq          int
	size         int64
	modified     time.Time
}

// 只有存在对应的主文件时，才把末尾的数字解释成轮转序号。
// 例如服务 db.1 自己也可能是一个合法的容器名。
func listLogParts(dir string) ([]logPart, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	names := make(map[string]bool)
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".log") {
			names[strings.TrimSuffix(e.Name(), ".log")] = true
		}
	}
	parts := make([]logPart, 0, len(names))
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".log")
		if !ok || !names[name] {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return nil, err
		}
		part := logPart{source: name, path: filepath.Join(dir, e.Name()), size: info.Size(), modified: info.ModTime()}
		if dot := strings.LastIndexByte(name, '.'); dot > 0 && names[name[:dot]] {
			if n, err := strconv.Atoi(name[dot+1:]); err == nil && n > 0 && strconv.Itoa(n) == name[dot+1:] {
				part.source, part.seq = name[:dot], n
			}
		}
		parts = append(parts, part)
	}
	sort.Slice(parts, func(i, j int) bool {
		if parts[i].source == parts[j].source {
			return parts[i].seq < parts[j].seq
		}
		return parts[i].source < parts[j].source
	})
	return parts, nil
}

// 最后一条已落盘日志就是读取位置。Docker 的 Since 包含边界，
// 同一纳秒的多条记录按已写条数跳过，避免单独的游标文件与日志不同步。
type logPosition struct {
	timestamp time.Time
	count     int
}

func (lc *LogCollector) lastPosition(source string) (pos logPosition, err error) {
	dates, err := lc.ListDates()
	if err != nil {
		return pos, err
	}
	for _, date := range dates {
		parts, err := listLogParts(filepath.Join(lc.logDir, date))
		if err != nil {
			return pos, err
		}
		for i := len(parts) - 1; i >= 0; i-- {
			if parts[i].source != source || parts[i].size == 0 {
				continue
			}
			done, err := pos.readBoundary(parts[i])
			if err != nil || done {
				return pos, err
			}
		}
		if pos.count > 0 {
			break
		}
	}
	return pos, nil
}

// 从文件末尾倒读，通常只需一块。额外读取 40 字节以覆盖跨块的时间戳。
func (pos *logPosition) readBoundary(part logPart) (done bool, err error) {
	f, err := os.Open(part.path)
	if err != nil {
		return false, err
	}
	defer func() {
		if closeErr := f.Close(); err == nil && closeErr != nil {
			done, err = false, closeErr
		}
	}()
	const block = 64 * 1024
	buf := make([]byte, block+40)
	for end := part.size; end > 0; {
		start := max(int64(0), end-block)
		n, err := f.ReadAt(buf, start)
		if err != nil && err != io.EOF {
			return false, err
		}
		boundary := min(n, int(end-start))
		for boundary > 0 {
			i := bytes.LastIndexByte(buf[:boundary], '\n')
			if i < 0 && start != 0 {
				break
			}
			boundary = i
			prefix := buf[i+1 : min(n, i+1+40)]
			space := bytes.IndexByte(prefix, ' ')
			if space <= 0 {
				continue
			}
			ts, err := time.Parse(time.RFC3339Nano, string(prefix[:space]))
			if err != nil {
				continue
			}
			if pos.count > 0 && !pos.timestamp.Equal(ts) {
				return true, nil
			}
			pos.timestamp = ts
			pos.count++
		}
		end = start
	}
	return false, nil
}

func (lc *LogCollector) ListContainersForDate(date string) ([]LogFileInfo, error) {
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return nil, err
	}
	parts, err := listLogParts(filepath.Join(lc.logDir, date))
	if err != nil {
		return nil, err
	}
	files := make([]LogFileInfo, 0)
	index := make(map[string]int)
	latest := make(map[string]time.Time)
	for _, part := range parts {
		name := normalizeContainerName(part.source)
		i, ok := index[name]
		if !ok {
			i = len(files)
			index[name] = i
			files = append(files, LogFileInfo{Name: name, Date: date})
		}
		files[i].Size += part.size
		if part.modified.After(latest[name]) {
			latest[name] = part.modified
			files[i].ModTime = part.modified.Format(time.RFC3339)
		}
	}
	return files, nil
}

type historyLine struct {
	timestamp time.Time
	order     int
	text      string
}

func (a historyLine) before(b historyLine) bool {
	if a.timestamp.Equal(b.timestamp) {
		return a.order < b.order
	}
	return a.timestamp.Before(b.timestamp)
}

type historyTail []historyLine

func (h historyTail) Len() int           { return len(h) }
func (h historyTail) Less(i, j int) bool { return h[i].before(h[j]) }
func (h historyTail) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *historyTail) Push(v any)        { *h = append(*h, v.(historyLine)) }
func (h *historyTail) Pop() any {
	i := len(*h) - 1
	v := (*h)[i]
	*h = (*h)[:i]
	return v
}

// Keep raw, stdout and stderr records separate, including legacy records
// without a timestamp. The prefix remains intact when the body is hidden.
func archiveBody(text string) (stamp time.Time, stream int, body string) {
	body = text
	if i := strings.IndexByte(text, ' '); i > 0 && i <= 40 {
		if ts, err := time.Parse(time.RFC3339Nano, text[:i]); err == nil {
			stamp, body = ts, text[i+1:]
		}
	}
	if rest, ok := strings.CutPrefix(body, "[stdout] "); ok {
		stream, body = 1, rest
	} else if rest, ok := strings.CutPrefix(body, "[stderr] "); ok {
		stream, body = 2, rest
	}
	return
}

// Read only enough of the same replica's older files to decide whether
// midnight split a private block. Previous rows never enter the result heap.
func (lc *LogCollector) previousBlock(date, source string, stream int, fallback logprivacy.PrivateBlock) (logprivacy.PrivateBlock, error) {
	dates, err := lc.ListDates()
	if err != nil {
		return fallback, err
	}
	const budget = 1 << 20
	remaining := int64(budget)
	for _, day := range dates {
		if day >= date {
			continue
		}
		parts, err := listLogParts(filepath.Join(lc.logDir, day))
		if err != nil {
			return fallback, err
		}
		for i := len(parts) - 1; i >= 0; i-- {
			p := parts[i]
			if p.source != source || p.size == 0 {
				continue
			}
			n := min(p.size, remaining)
			buf := make([]byte, n)
			f, err := os.Open(p.path)
			if err != nil {
				return fallback, err
			}
			_, readErr := f.ReadAt(buf, p.size-n)
			closeErr := f.Close()
			if readErr != nil {
				return fallback, readErr
			}
			if closeErr != nil {
				return fallback, closeErr
			}
			buf = bytes.TrimSuffix(buf, []byte{'\n'})
			for len(buf) > 0 {
				at := bytes.LastIndexByte(buf, '\n')
				if at < 0 && n < p.size {
					break // incomplete first line of a bounded read
				}
				_, channel, body := archiveBody(string(buf[at+1:]))
				if channel == stream {
					if block, known := logprivacy.PreviousBlock(body); known {
						return block, nil
					}
				}
				buf = buf[:max(0, at)]
			}
			remaining -= n
			if remaining == 0 {
				return fallback, nil
			}
		}
	}
	return logprivacy.PrivateBlock{}, nil
}

// 分片和多副本可能存在时间交错，按时间选取最后 tail 条。
// 无时间戳的旧版文件按分片序号和行号保序。
func (lc *LogCollector) ReadLog(date, name string, tail int) ([]string, int, error) {
	if name == "" || strings.Contains(name, "..") || name != sanitizeFilename(name) {
		return nil, 0, fmt.Errorf("invalid container name")
	}
	if _, err := time.Parse(time.DateOnly, date); err != nil {
		return nil, 0, err
	}
	parts, err := listLogParts(filepath.Join(lc.logDir, date))
	if err != nil {
		return nil, 0, err
	}
	if tail <= 0 {
		tail = 500
	}
	tail = min(tail, 10000)
	keep := make(historyTail, 0, tail)
	total := 0
	found := false
	var source string
	var blocks [3]logprivacy.PrivateBlock
	var seen [3]bool
	for _, p := range parts {
		if normalizeContainerName(p.source) != name {
			continue
		}
		found = true
		if p.source != source {
			source = p.source
			blocks = [3]logprivacy.PrivateBlock{}
			seen = [3]bool{}
		}
		f, err := os.Open(p.path)
		if err != nil {
			return nil, 0, err
		}
		scanner := bufio.NewScanner(io.LimitReader(f, p.size))
		scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for scanner.Scan() {
			total++
			text := scanner.Text()
			stamp, stream, body := archiveBody(text)
			line := historyLine{order: total, text: text, timestamp: stamp}
			if !seen[stream] {
				seen[stream] = true
				if fallback, known := logprivacy.PreviousBlock(body); !known {
					blocks[stream], err = lc.previousBlock(date, source, stream, fallback)
					if err != nil {
						_ = f.Close()
						return nil, 0, err
					}
				}
			}
			// Inspect block boundaries before discarding rows outside the tail.
			if blocks[stream].Contains(body) {
				line.text = text[:len(text)-len(body)] + logprivacy.Omitted
			}
			if len(keep) < tail {
				heap.Push(&keep, line)
			} else if keep[0].before(line) {
				keep[0] = line
				heap.Fix(&keep, 0)
			}
		}
		if err := f.Close(); err != nil {
			return nil, 0, err
		}
		if err := scanner.Err(); err != nil {
			return nil, 0, err
		}
	}
	if !found {
		return nil, 0, os.ErrNotExist
	}
	sort.Sort(keep)
	lines := make([]string, len(keep))
	for i, line := range keep {
		text := line.text
		if _, body := splitDockerTimestamp(text); strings.HasPrefix(body, "[stdout] ") || strings.HasPrefix(body, "[stderr] ") {
			start := len(text) - len(body) + len("[stdout] ")
			lines[i] = text[:start] + logprivacy.Text(text[start:])
		} else {
			lines[i] = logprivacy.Text(text)
		}
	}
	return lines, total, nil
}
