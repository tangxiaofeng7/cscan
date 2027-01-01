package worker

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.mongodb.org/mongo-driver/x/bsonx/bsoncore"
	"go.mongodb.org/mongo-driver/x/mongo/driver/wiremessage"
)

// fakeMongo 只实现写入所需的协议，可模拟写入延迟与中断，用来验证日志不丢失、不重复。
type fakeMongo struct {
	latency atomic.Int64
	down    atomic.Bool

	mu       sync.Mutex
	docs     map[primitive.ObjectID]mongoLogDoc
	repeated int
}

func newFakeMongo(t *testing.T, latency time.Duration) (*fakeMongo, *mongo.Database) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	fake := &fakeMongo{docs: make(map[primitive.ObjectID]mongoLogDoc)}
	fake.latency.Store(int64(latency))
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go fake.serve(conn)
		}
	}()
	// mongo-driver v1 在未声明 Server API 时会用旧协议发起握手。
	// 测试客户端指定 v1，使 hello 与日志写入都使用 OP_MSG。
	client, err := mongo.Connect(t.Context(), options.Client().SetHosts([]string{listener.Addr().String()}).
		SetServerAPIOptions(options.ServerAPI(options.ServerAPIVersion1)).
		SetDirect(true).SetRetryWrites(false).SetServerSelectionTimeout(time.Second))
	require.NoError(t, err)
	t.Cleanup(func() {
		listener.Close()
		_ = client.Disconnect(context.Background())
	})
	return fake, client.Database("fixture")
}

// logs 返回已入库的日志，按产生顺序排列。
func (f *fakeMongo) logs() []mongoLogDoc {
	f.mu.Lock()
	defer f.mu.Unlock()
	docs := make([]mongoLogDoc, 0, len(f.docs))
	for _, doc := range f.docs {
		docs = append(docs, doc)
	}
	sort.Slice(docs, func(i, j int) bool {
		if !docs[i].CreateTime.Equal(docs[j].CreateTime) {
			return docs[i].CreateTime.Before(docs[j].CreateTime)
		}
		return docs[i].Seq < docs[j].Seq
	})
	return docs
}

func (f *fakeMongo) serve(conn net.Conn) {
	defer conn.Close()
	for {
		var size [4]byte
		if _, err := io.ReadFull(conn, size[:]); err != nil {
			return
		}
		n := binary.LittleEndian.Uint32(size[:])
		if n < 16 || n > 48000000 {
			return
		}
		message := make([]byte, n)
		copy(message, size[:])
		if _, err := io.ReadFull(conn, message[4:]); err != nil {
			return
		}
		_, request, _, op, rest, ok := wiremessage.ReadHeader(message)
		if !ok || op != wiremessage.OpMsg {
			return
		}
		reply := bson.D{
			{Key: "ok", Value: 1}, {Key: "isWritablePrimary", Value: true}, {Key: "helloOk", Value: true},
			{Key: "maxBsonObjectSize", Value: 16 << 20}, {Key: "maxMessageSizeBytes", Value: 48000000},
			{Key: "maxWriteBatchSize", Value: 100000}, {Key: "minWireVersion", Value: 0}, {Key: "maxWireVersion", Value: 17},
		}
		if records := insertedDocuments(rest); len(records) > 0 {
			time.Sleep(time.Duration(f.latency.Load()))
			if f.down.Load() {
				return // 连接中断，客户端无法得知是否写入
			}
			reply = append(reply, f.store(records)...)
		}
		start, out := wiremessage.AppendHeaderStart(nil, 1, request, wiremessage.OpMsg)
		out = wiremessage.AppendMsgSectionType(wiremessage.AppendMsgFlags(out, 0), wiremessage.SingleDocument)
		body, err := bson.Marshal(reply)
		if err != nil {
			return
		}
		out = append(out, body...)
		if _, err := conn.Write(bsoncore.UpdateLength(out, start, int32(len(out)))); err != nil {
			return
		}
	}
}

func TestFakeMongoRejectsUnsupportedOpcode(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	require.NoError(t, client.SetDeadline(time.Now().Add(time.Second)))
	go new(fakeMongo).serve(server)
	_, err := client.Write(wiremessage.AppendHeader(nil, 16, 1, 0, wiremessage.OpReply))
	require.NoError(t, err)
	_, err = client.Read(make([]byte, 1))
	require.ErrorIs(t, err, io.EOF)
}

func (f *fakeMongo) store(records []bsoncore.Document) bson.D {
	f.mu.Lock()
	defer f.mu.Unlock()
	var failures bson.A
	for index, record := range records {
		var doc mongoLogDoc
		if bson.Unmarshal(record, &doc) != nil {
			continue
		}
		if _, exists := f.docs[doc.Id]; exists {
			f.repeated++
			failures = append(failures, bson.D{{Key: "index", Value: index}, {Key: "code", Value: 11000}, {Key: "errmsg", Value: "E11000 duplicate key error"}})
			continue
		}
		f.docs[doc.Id] = doc
	}
	reply := bson.D{{Key: "n", Value: len(records) - len(failures)}}
	if len(failures) > 0 {
		reply = append(reply, bson.E{Key: "writeErrors", Value: failures})
	}
	return reply
}

func insertedDocuments(rest []byte) (documents []bsoncore.Document) {
	_, rest, ok := wiremessage.ReadMsgFlags(rest)
	for ok && len(rest) > 0 {
		var kind wiremessage.SectionType
		if kind, rest, ok = wiremessage.ReadMsgSectionType(rest); !ok {
			break
		}
		if kind == wiremessage.SingleDocument {
			_, rest, ok = wiremessage.ReadMsgSectionSingleDocument(rest)
		} else {
			_, documents, rest, ok = wiremessage.ReadMsgSectionDocumentSequence(rest)
		}
	}
	return documents
}
