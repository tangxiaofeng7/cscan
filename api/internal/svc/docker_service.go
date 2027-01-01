package svc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"cscan/api/internal/config"
	"cscan/internal/logprivacy"

	"github.com/docker/docker/api/types/container"
	"github.com/docker/docker/client"
	"github.com/docker/docker/pkg/stdcopy"
)

// DockerService 封装 Docker SDK,提供 cscan 相关容器发现与日志读取能力
type DockerService struct {
	cli        logSource
	prefix     string
	registry   string
	extraNames map[string]struct{}
}

// ContainerLogLine 单行容器日志
type ContainerLogLine struct {
	Stream string `json:"stream"`
	TS     string `json:"ts"`
	Line   string `json:"line"`
}

// ContainerInfo 对外暴露的容器摘要
type ContainerInfo struct {
	ID     string           `json:"id"`
	Name   string           `json:"name"`
	Image  string           `json:"image"`
	State  string           `json:"state"`
	Status string           `json:"status"`
	Ports  []container.Port `json:"ports"`
}

// NewDockerService 构造 DockerService;若 Docker 守护不可达,返回错误
func NewDockerService(cfg config.DockerConfig) (*DockerService, error) {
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
	return &DockerService{cli: cli, prefix: prefix, registry: cfg.ImageRegistry, extraNames: extras}, nil
}

func (s *DockerService) Close() {
	if s != nil && s.cli != nil {
		_ = s.cli.Close()
	}
}

// Apply the same repository boundary to listing, live reads and collection.
// For example, a repository named "demo" does not include "demo-extra".
func allowedLogSource(name, image, prefix, registry string, extra map[string]struct{}) bool {
	if name == "" {
		return false
	}
	if _, ok := extra[name]; ok {
		return true
	}
	if prefix != "" && (strings.HasPrefix(name, prefix+"-") || strings.HasPrefix(name, prefix+"_")) {
		return true
	}
	repo := strings.TrimSuffix(registry, "/")
	if repo == "" {
		return false
	}
	rest, ok := strings.CutPrefix(image, repo)
	if !ok {
		return false
	}
	if rest == "" || strings.HasPrefix(rest, "/") {
		return true
	}
	// Do not mistake a registry port followed by another path for an image tag.
	return (rest[0] == ':' || rest[0] == '@') && !strings.Contains(rest, "/")
}

// swarmReplicaSuffix 匹配 Docker Swarm 任务容器名后缀：.<replica>.<task_id>
// 例如 cscan_api.1.a1b2c3d4e5f6 -> 匹配 ".1.a1b2c3d4e5f6"
// 非 swarm 普通容器名（如 cscan_api）不匹配，保持原样。
var swarmReplicaSuffix = regexp.MustCompile(`\.\d+\.[0-9a-f]{8,}$`)

// normalizeContainerName 剥离 Docker Swarm 任务容器名中的副本后缀，
// 将 cscan_api.1.a1b2c3d4e5f6 归一化为 cscan_api，方便日志聚合与展示。
// 普通容器名原样返回。
func normalizeContainerName(name string) string {
	return swarmReplicaSuffix.ReplaceAllString(name, "")
}

// ListCscanContainers 列出所有 cscan 相关容器(含已停止)
func (s *DockerService) ListCscanContainers(ctx context.Context) ([]ContainerInfo, error) {
	list, err := s.cli.ContainerList(ctx, container.ListOptions{All: true})
	if err != nil {
		return nil, errors.New("container list unavailable")
	}
	out := make([]ContainerInfo, 0, len(list))
	for _, c := range list {
		name := ""
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		name = normalizeContainerName(name)
		if c.ID == "" || !allowedLogSource(name, c.Image, s.prefix, s.registry, s.extraNames) {
			continue
		}
		// Labels may contain credentials. Do not send them to the console.
		out = append(out, ContainerInfo{
			ID:     c.ID,
			Name:   name,
			Image:  c.Image,
			State:  c.State,
			Status: c.Status,
			Ports:  c.Ports,
		})
	}
	return out, nil
}

// Resolve a display name or a full ID against the current authorized list.
// A normalized name can identify more than one replica. Never let the daemon
// interpret a user-provided string as a partial ID or resolve it again.
var (
	ErrLogSourceUnavailable = errors.New("log source unavailable")
	ErrLogTail              = errors.New("invalid log tail")
	errLogRead              = errors.New("container log read failed")
)

func (s *DockerService) openLogs(ctx context.Context, name, tail, since string, follow bool) (io.ReadCloser, error) {
	if tail == "" {
		tail = "1000"
	}
	n, err := strconv.ParseUint(tail, 10, 32)
	if err != nil || n == 0 || n > 10000 {
		return nil, ErrLogTail
	}
	rows, err := s.ListCscanContainers(ctx)
	if err != nil {
		return nil, errLogRead
	}
	var id string
	for _, row := range rows {
		if row.Name != name && row.ID != name {
			continue
		}
		if id != "" && row.ID != id {
			return nil, ErrLogSourceUnavailable
		}
		id = row.ID
	}
	if id == "" {
		return nil, ErrLogSourceUnavailable
	}
	r, err := s.cli.ContainerLogs(ctx, id, container.LogsOptions{
		ShowStdout: true, ShowStderr: true, Follow: follow, Tail: strconv.FormatUint(n, 10), Since: since, Timestamps: true,
	})
	if err != nil {
		return nil, errLogRead
	}
	return r, nil
}

// FetchLogs only returns a complete, successfully closed response.
func (s *DockerService) FetchLogs(ctx context.Context, name, tail, since string) ([]ContainerLogLine, error) {
	r, err := s.openLogs(ctx, name, tail, since, false)
	if err != nil {
		return nil, err
	}
	return parseLogStream(r)
}

func (s *DockerService) StreamLogs(ctx context.Context, name, tail, since string, onLine func(ContainerLogLine), onEnd func(string)) error {
	r, err := s.openLogs(ctx, name, tail, since, true)
	if err != nil {
		return err
	}
	err = consumeLogStream(r, newLineWriter("stdout", onLine), newLineWriter("stderr", onLine))
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return errLogRead
	}
	if onEnd != nil {
		onEnd("container stopped or stream closed")
	}
	return nil
}

// splitDockerTimestamp 拆分 docker Timestamps:true 格式: `2026-07-24T10:11:12.345678901Z <body>`
func splitDockerTimestamp(line string) (ts string, body string) {
	idx := strings.IndexByte(line, ' ')
	if idx <= 0 || idx > 40 {
		return "", line
	}
	if _, err := time.Parse(time.RFC3339Nano, line[:idx]); err != nil {
		return "", line
	}
	return line[:idx], line[idx+1:]
}

// The SDK's StdCopy treats EOF in an incomplete header or payload as success.
// Read the documented multiplexed format strictly for both display and archive.
// Never forward Systemerr content, even through the error chain.
func consumeLogStream(r io.ReadCloser, stdout, stderr *lineWriter) (err error) {
	defer func() {
		if closeErr := r.Close(); closeErr != nil && err == nil {
			err = errLogRead
		}
	}()
	const maxFrameBytes = 16 << 20
	var header [8]byte
	var frame []byte
	reader := bufio.NewReader(r)
	for {
		if _, readErr := io.ReadFull(reader, header[:]); readErr != nil {
			if readErr == io.EOF {
				break
			}
			return errLogRead
		}
		dst := stdout
		switch stdcopy.StdType(header[0]) {
		case stdcopy.Stdout, stdcopy.Stdin:
		case stdcopy.Stderr:
			dst = stderr
		default:
			return errLogRead
		}
		size := binary.BigEndian.Uint32(header[4:])
		if size > maxFrameBytes || header[1] != 0 || header[2] != 0 || header[3] != 0 {
			return errLogRead
		}
		if int(size) > cap(frame) {
			frame = make([]byte, size)
		}
		frame = frame[:size]
		if _, readErr := io.ReadFull(reader, frame); readErr != nil {
			return errLogRead
		}
		if _, writeErr := dst.Write(frame); writeErr != nil {
			return writeErr
		}
	}
	if err := stdout.flush(); err != nil {
		return err
	}
	return stderr.flush()
}

func parseLogStream(r io.ReadCloser) ([]ContainerLogLine, error) {
	out := make([]ContainerLogLine, 0, 256)
	// Bound the accumulated data independently of daemon-side tail handling.
	remaining := 32 << 20
	collect := func(line ContainerLogLine) error {
		remaining -= len(line.Line) + len(line.TS)
		if len(out) >= 10000 || remaining < 0 {
			return errLogRead
		}
		out = append(out, line)
		return nil
	}
	if err := consumeLogStream(r, &lineWriter{stream: "stdout", onLine: collect}, &lineWriter{stream: "stderr", onLine: collect}); err != nil {
		return nil, errLogRead
	}
	return out, nil
}

// 一条逻辑行可能跨越多个 Docker 帧。超长行只保留时间戳和明确的省略标记，
// 直到换行才恢复读取，防止被拆开的敏感信息绕过过滤。
const maxLineBytes = 1 << 20

type lineWriter struct {
	stream   string
	onLine   func(ContainerLogLine) error
	carry    []byte
	overflow bool
	private  logprivacy.PrivateBlock
	mu       sync.Mutex
}

func newLineWriter(stream string, onLine func(ContainerLogLine)) *lineWriter {
	return &lineWriter{stream: stream, onLine: func(line ContainerLogLine) error {
		onLine(line)
		return nil
	}}
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	for len(p) > 0 {
		chunk, rest, end := bytes.Cut(p, []byte{'\n'})
		if !w.overflow {
			used := min(len(chunk), maxLineBytes-len(w.carry))
			w.carry = append(w.carry, chunk[:used]...)
			chunk = chunk[used:]
			if len(chunk) > 0 {
				w.overflow = true
				// Keep the private-block state even when this row itself is omitted.
				_, body := splitDockerTimestamp(string(w.carry))
				w.private.Contains(body)
			}
		}
		for len(chunk) > 0 {
			n := min(len(chunk), maxLineBytes)
			w.private.Contains(string(chunk[:n]))
			chunk = chunk[n:]
		}
		if end {
			if err := w.flushLocked(); err != nil {
				return 0, err
			}
		}
		p = rest
	}
	return n, nil
}

func (w *lineWriter) flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.flushLocked()
}

func (w *lineWriter) flushLocked() error {
	if len(w.carry) == 0 {
		return nil
	}
	ts, body := splitDockerTimestamp(string(w.carry))
	w.carry = w.carry[:0]
	if w.overflow {
		body = "[truncated] line exceeds 1 MiB"
		w.overflow = false
	} else if w.private.Contains(body) {
		body = logprivacy.Omitted
	}
	return w.onLine(ContainerLogLine{Stream: w.stream, TS: ts, Line: logprivacy.Text(body)})
}
