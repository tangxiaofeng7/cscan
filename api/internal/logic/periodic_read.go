package logic

import (
	"context"
	"reflect"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const (
	periodSnapshot  = "snapshot"
	periodRechecked = "rechecked"
)

var errPeriodChanged = reportError{409, "生成期间数据已变化，请重新生成"}

type periodRead struct {
	current, previous periodCounters
}

func (r periodRead) complete() bool {
	return len(r.current.missing) == 0 && len(r.previous.missing) == 0
}

// A positive topology response is required. A failed handshake, an expired
// snapshot or an authorization failure must never select the fallback.
func reportSnapshotAvailable(ctx context.Context, db *mongo.Database) (bool, error) {
	var topology struct {
		Wire    int32  `bson:"maxWireVersion"`
		SetName string `bson:"setName"`
		Router  string `bson:"msg"`
		Primary bool   `bson:"isWritablePrimary"`
		Replica bool   `bson:"isreplicaset"`
	}
	err := db.RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&topology)
	if err != nil {
		return false, err
	}
	if topology.Wire < 13 || (!topology.Primary && topology.SetName == "" && topology.Router != "isdbgrid") || topology.Replica {
		return false, reportError{503, "无法确认数据库读取方式，请稍后重试"}
	}
	return topology.SetName != "" || topology.Router == "isdbgrid", nil
}

func (l *ReportPeriodicGenerateLogic) readBothPeriods(w periodRange) periodRead {
	read := periodRead{current: l.periodCounters(w.start, w.end)}
	if len(read.current.missing) == 0 {
		read.previous = l.compareCounters(w.prevStart, w.prevEnd, false)
	}
	return read
}

// Keep GridFS writes and replays out of the read session. The driver passes
// the first aggregate's atClusterTime to all subsequent snapshot reads.
func (l *ReportPeriodicGenerateLogic) readPeriod(w periodRange) (periodRead, string, error) {
	db := l.svcCtx.MongoDB
	supported, err := reportSnapshotAvailable(l.ctx, db)
	if err != nil {
		return periodRead{}, "", err
	}
	if supported {
		session, err := db.Client().StartSession(options.Session().SetSnapshot(true))
		if err != nil {
			return periodRead{}, "", err
		}
		defer session.EndSession(l.ctx)
		reader := NewReportPeriodicGenerateLogic(mongo.NewSessionContext(l.ctx, session), l.svcCtx)
		read := reader.readBothPeriods(w)
		if !read.complete() {
			return read, "", nil
		}
		return read, periodSnapshot, nil
	}
	// Standalone MongoDB has no cross-collection snapshot reads. Compare
	// both periods including all displayed highlights, their IDs and states.
	first := l.readBothPeriods(w)
	if !first.complete() {
		return first, "", nil
	}
	second := l.readBothPeriods(w)
	if !second.complete() {
		return second, "", nil
	}
	if !reflect.DeepEqual(first, second) {
		return periodRead{}, "", errPeriodChanged
	}
	return first, periodRechecked, nil
}

func periodReadLabel(method string) string {
	switch method {
	case periodSnapshot:
		return "同一数据库快照"
	case periodRechecked:
		return "两次读取结果一致，无法保证同一时点"
	default:
		return "未记录读取方式"
	}
}
