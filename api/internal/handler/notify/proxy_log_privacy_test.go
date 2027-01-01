package notify

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"cscan/api/internal/svc"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

// 直接模拟历史 BSON，验证读取不依赖当前写入端的校验。每行只污染一个字段，
// 避免一个无效字段导致整行被丢弃，掩盖其余字段的泄露。
func TestProxyLogStoredPrivacy(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	const private = "private-log-fixture"
	const secret = "token=" + private
	const nodeID = "0123456789abcdef01234567"
	at := time.Date(2025, 7, 1, 12, 0, 0, 0, time.UTC)
	read := func(name, kind, body string, valid any, legacy bson.A) {
		mt.Run(name, func(mt *mtest.T) {
			doc := bson.D{{Key: "_id", Value: kind}, {Key: "items", Value: append(legacy, valid)}}
			mt.AddMockResponses(mtest.CreateCursorResponse(0, "test.proxy_request_log", mtest.FirstBatch, doc))
			handler := ProxyRequestsHandler(&svc.ServiceContext{MongoDB: mt.DB})
			result := proxyRequest(mt.T, handler, body, http.StatusOK)
			require.NotContains(mt, result, private)

			// 既不能泄露旧记录，也不能让正常记录或正常字段消失。
			var page struct {
				Data struct{ Items []map[string]any }
			}
			require.NoError(mt, json.Unmarshal([]byte(result), &page))
			raw, err := json.Marshal(valid)
			require.NoError(mt, err)
			var expected map[string]any
			require.NoError(mt, json.Unmarshal(raw, &expected))
			require.Contains(mt, page.Data.Items, expected)

			events := mt.GetAllStartedEvents()
			require.Len(mt, events, 1)
			require.Equal(mt, "find", events[0].CommandName)
			require.Equal(mt, "proxy_request_log", events[0].Command.Lookup("find").StringValue())
			require.Equal(mt, kind, events[0].Command.Lookup("filter", "_id").StringValue())
		})
	}

	admin := model.ProxyRequestRecord{
		At: at, Operation: "config/get", Actor: "Taylor", IP: "192.0.2.1", Status: 200, DurationMS: 5,
	}
	operation, actor, address := admin, admin, admin
	operation.Operation += "?" + secret
	actor.Actor = secret
	address.IP = "192.0.2.1 " + secret
	adminRows := bson.A{operation, actor, address}
	read("default", "admin", "{}", admin, adminRows)
	read("admin", "admin", `{"kind":"admin"}`, admin, adminRows)

	check := model.ProxyCheckRecord{
		At: at, NodeID: nodeID, NodeName: "Office", OK: true, LatencyMS: 15, ExitIP: "203.0.113.7", Region: "us",
		Domestic: model.ProxyCheckLink{OK: true, LatencyMS: 25, ExitIP: "192.0.2.7", Region: "cn"},
		Overseas: model.ProxyCheckLink{OK: true, LatencyMS: 15, ExitIP: "203.0.113.7", Region: "us"},
	}
	failure := model.ProxyCheckRecord{At: at, NodeID: nodeID, NodeName: "Legacy"}
	summary, domestic, overseas := failure, failure, failure
	summary.Error = "Authorization: Bearer " + private
	domestic.Domestic.Error = "internal diagnostic " + private
	overseas.Overseas.Error = "legacy note " + secret
	checkRows := bson.A{summary, domestic, overseas}
	for _, field := range []func(*model.ProxyCheckRecord) *string{
		func(r *model.ProxyCheckRecord) *string { return &r.NodeID },
		func(r *model.ProxyCheckRecord) *string { return &r.NodeName },
		func(r *model.ProxyCheckRecord) *string { return &r.ExitIP },
		func(r *model.ProxyCheckRecord) *string { return &r.Region },
		func(r *model.ProxyCheckRecord) *string { return &r.Domestic.ExitIP },
		func(r *model.ProxyCheckRecord) *string { return &r.Domestic.Region },
		func(r *model.ProxyCheckRecord) *string { return &r.Overseas.ExitIP },
		func(r *model.ProxyCheckRecord) *string { return &r.Overseas.Region },
	} {
		row := check
		*field(&row) = secret
		checkRows = append(checkRows, row)
	}
	read("checks", "checks", `{"kind":"checks"}`, check, checkRows)

	traffic := model.ProxyTrafficRecord{
		At: at, TaskID: "018d9213-cd9f-7e0a-8dc2-59f17f9b2d7a-13", NodeID: nodeID,
		NodeName: "Office", Method: "POST", Status: 200, DurationMS: 18,
	}
	task, node, name, method := traffic, traffic, traffic, traffic
	task.TaskID = secret
	node.NodeID = secret
	name.NodeName = "Office " + secret
	method.Method = "POST /?" + secret
	read("traffic", "traffic", `{"kind":"traffic"}`, traffic, bson.A{task, node, name, method})
}
