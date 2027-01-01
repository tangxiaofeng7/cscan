package worker

import (
	"regexp"
	"sync"
	"time"

	"cscan/internal/egress"
	"cscan/internal/logprivacy"
	"cscan/internal/model"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

// 只接收系统生成的任务 ID（含批次后缀）及普通节点标签。不要将 URL、配置或错误拼进记录。
var (
	trafficTaskID   = regexp.MustCompile(`^(?:[a-f0-9]{24}|[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12})(?:-[0-9]{1,10})?$`)
	trafficNodeName = regexp.MustCompile(`^[\pL\pN .:_·…()（）\[\]-]{1,64}$`)
)

// 每个 Worker 只有一个写入器。内存中仅保留最近一批，MongoDB 写入不占用请求线程。
type proxyTrafficLogger struct {
	mu      sync.Mutex
	pending []model.ProxyTrafficRecord
	next    int
	stop    chan struct{}
	done    chan struct{}
	closed  bool
}

func newProxyTrafficLogger(write func([]model.ProxyTrafficRecord) error) *proxyTrafficLogger {
	l := &proxyTrafficLogger{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(l.done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
			case <-l.stop:
			}
			l.mu.Lock()
			rows, closed := l.pending, l.closed
			l.pending, l.next = nil, 0
			l.mu.Unlock()
			if len(rows) > 0 && write(rows) != nil {
				// 不输出数据库错误原文，也不重试不确定是否已落库的批次。
				logx.Errorf("[Proxy] failed to persist %d traffic audit records", len(rows))
			}
			if closed {
				return
			}
		}
	}()
	return l
}

func (l *proxyTrafficLogger) observer(taskID, nodeID, nodeName string) func(egress.HTTPAuditEvent) {
	if l == nil {
		return nil
	}
	id, err := primitive.ObjectIDFromHex(nodeID)
	if err != nil || id.Hex() != nodeID {
		return nil
	}
	if !trafficTaskID.MatchString(taskID) {
		taskID = ""
	}
	if !trafficNodeName.MatchString(nodeName) || logprivacy.IsSensitive(nodeName) {
		nodeName = nodeID
	}
	return func(event egress.HTTPAuditEvent) {
		row := model.ProxyTrafficRecord{At: event.At, TaskID: taskID, NodeID: nodeID, NodeName: nodeName,
			Method: event.Method, Status: event.Status, DurationMS: event.DurationMS}
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.closed {
			return
		}
		if len(l.pending) < model.ProxyRequestLimit {
			l.pending = append(l.pending, row)
			return
		}
		// 超出单个日志窗口时覆盖最早加入的记录，跨 Worker 的时间排序由数据库完成。
		l.pending[l.next] = row
		l.next = (l.next + 1) % model.ProxyRequestLimit
	}
}

func (l *proxyTrafficLogger) close() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if !l.closed {
		l.closed = true
		close(l.stop)
	}
	l.mu.Unlock()
	<-l.done
}
