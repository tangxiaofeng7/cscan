package model

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// 管理请求、节点检测和实际 HTTP 流量分别保留最近 500 条。请求体、查询参数和认证头不入库。
const ProxyRequestLimit = 500

type ProxyRequestRecord struct {
	At         time.Time `bson:"at" json:"at"`
	Operation  string    `bson:"operation" json:"operation"`
	Actor      string    `bson:"actor" json:"actor"`
	IP         string    `bson:"ip" json:"ip"`
	Status     int       `bson:"status" json:"status"`
	DurationMS int64     `bson:"duration_ms" json:"durationMs"`
}

type ProxyRequests struct {
	Items []ProxyRequestRecord `bson:"items" json:"items"`
}

// ProxyCheckLink 一条链路（国内或海外）的检测结果，出口信息取自该地区的回显服务。Error 仅使用检测逻辑生成的固定提示。
type ProxyCheckLink struct {
	OK        bool   `bson:"ok" json:"ok"`
	LatencyMS int64  `bson:"latency_ms" json:"latencyMs"`
	ExitIP    string `bson:"exit_ip,omitempty" json:"exitIp,omitempty"`
	Region    string `bson:"region,omitempty" json:"region,omitempty"`
	Error     string `bson:"error,omitempty" json:"error,omitempty"`
}

// ProxyCheckRecord 留存检测当时的节点名称。LatencyMS、ExitIP 与 Region 汇总自可达的链路（海外优先），供只读这些字段的旧页面使用。
type ProxyCheckRecord struct {
	At        time.Time      `bson:"at" json:"at"`
	NodeID    string         `bson:"node_id" json:"nodeId"`
	NodeName  string         `bson:"node_name" json:"nodeName"`
	OK        bool           `bson:"ok" json:"ok"`
	LatencyMS int64          `bson:"latency_ms" json:"latencyMs"`
	ExitIP    string         `bson:"exit_ip,omitempty" json:"exitIp,omitempty"`
	Region    string         `bson:"region,omitempty" json:"region,omitempty"`
	Error     string         `bson:"error,omitempty" json:"error,omitempty"`
	Domestic  ProxyCheckLink `bson:"domestic" json:"domestic"`
	Overseas  ProxyCheckLink `bson:"overseas" json:"overseas"`
}

type ProxyChecks struct {
	Items []ProxyCheckRecord `bson:"items" json:"items"`
}

// ProxyTrafficRecord 由 Worker 写入。仅包含任务标识、代理节点与 HTTP 往返元数据。
type ProxyTrafficRecord struct {
	At         time.Time `bson:"at" json:"at"`
	TaskID     string    `bson:"task_id" json:"taskId"`
	NodeID     string    `bson:"node_id" json:"nodeId"`
	NodeName   string    `bson:"node_name" json:"nodeName"`
	Method     string    `bson:"method" json:"method"`
	Status     int       `bson:"status" json:"status"`
	DurationMS int64     `bson:"duration_ms" json:"durationMs"`
}

type ProxyTraffic struct {
	Items []ProxyTrafficRecord `bson:"items" json:"items"`
}

func RecordProxyRequest(ctx context.Context, db *mongo.Database, row ProxyRequestRecord) error {
	return appendProxyLog(ctx, db, "admin", bson.M{"$each": bson.A{row}, "$position": 0})
}

func RecordProxyChecks(ctx context.Context, db *mongo.Database, rows []ProxyCheckRecord) error {
	if len(rows) == 0 {
		return nil
	}
	// 同批检测并发执行，按检测时间排序，保留最新的记录。
	return appendProxyLog(ctx, db, "checks", bson.M{"$each": rows, "$sort": bson.M{"at": -1}})
}

func RecordProxyTraffic(ctx context.Context, db *mongo.Database, rows []ProxyTrafficRecord) error {
	if len(rows) == 0 {
		return nil
	}
	return appendProxyLog(ctx, db, "traffic", bson.M{"$each": rows, "$sort": bson.M{"at": -1}})
}

func appendProxyLog(ctx context.Context, db *mongo.Database, kind string, push bson.M) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	push["$slice"] = ProxyRequestLimit
	_, err := db.Collection("proxy_request_log").UpdateOne(ctx, bson.M{"_id": kind}, bson.M{
		"$push": bson.M{"items": push},
	}, options.Update().SetUpsert(true))
	return err
}

func ReadProxyRequests(ctx context.Context, db *mongo.Database) (ProxyRequests, error) {
	rows := ProxyRequests{Items: []ProxyRequestRecord{}}
	err := readProxyLog(ctx, db, "admin", &rows)
	return rows, err
}

func ReadProxyChecks(ctx context.Context, db *mongo.Database) (ProxyChecks, error) {
	rows := ProxyChecks{Items: []ProxyCheckRecord{}}
	err := readProxyLog(ctx, db, "checks", &rows)
	return rows, err
}

func ReadProxyTraffic(ctx context.Context, db *mongo.Database) (ProxyTraffic, error) {
	rows := ProxyTraffic{Items: []ProxyTrafficRecord{}}
	err := readProxyLog(ctx, db, "traffic", &rows)
	return rows, err
}

func readProxyLog(ctx context.Context, db *mongo.Database, kind string, result any) error {
	err := db.Collection("proxy_request_log").FindOne(ctx, bson.M{"_id": kind}).Decode(result)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil
	}
	return err
}
