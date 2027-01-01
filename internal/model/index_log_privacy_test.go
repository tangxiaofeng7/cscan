package model

import (
	"bytes"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

// MongoDB 错误可能含重复键的原始值。保留定位失败所需的日志标记，
// 测试失败时也不能把捕获的日志或驱动错误正文打印到测试报告中。
func TestIndexLogPrivacy(t *testing.T) {
	const private = "synthetic-private-index-value"
	failure := func(code int32) bson.D {
		return mtest.CreateCommandErrorResponse(mtest.CommandError{
			Code: code, Message: "dup key: { label: " + private + " }",
		})
	}
	writeFailure := mtest.CreateWriteErrorsResponse(mtest.WriteError{Code: 11000, Message: private})
	success := mtest.CreateSuccessResponse()

	// logx 的输出目标是进程级设置，子测试顺序执行。
	var logs bytes.Buffer
	previous := logx.Reset()
	defer logx.SetWriter(previous)
	logx.SetWriter(logx.NewWriter(&logs))
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	check := func(mt *mtest.T, module, operation string, commands ...string) {
		mt.Helper()
		var actual []string
		for _, event := range mt.GetAllStartedEvents() {
			actual = append(actual, event.CommandName)
		}
		require.Equal(mt, commands, actual)
		output := logs.String()
		if !strings.Contains(output, "["+module+"]") || !strings.Contains(output, operation) {
			mt.Errorf("missing diagnostic for %s %s", module, operation)
		}
		if strings.Contains(output, private) {
			mt.Error("database error details were written to the log")
		}
	}
	for _, tc := range []struct {
		module string
		create func(*mongo.Database)
	}{
		{"AssetModel", func(db *mongo.Database) { NewAssetModel(db) }},
		{"AssetTargetMetaModel", func(db *mongo.Database) { NewAssetTargetMetaModel(db) }},
		{"CronTaskModel", func(db *mongo.Database) { NewCronTaskModel(db) }},
		{"DirScanResultModel", func(db *mongo.Database) { NewDirScanResultModel(db) }},
		{"MainTaskModel", func(db *mongo.Database) { NewMainTaskModel(db) }},
		{"ScanDiff", func(db *mongo.Database) { NewScanDiffModel(db) }},
		{"VulModel", func(db *mongo.Database) { NewVulModel(db) }},
		{"WorkspaceBaseline", func(db *mongo.Database) { NewWorkspaceBaselineModel(db) }},
	} {
		mt.Run(tc.module, func(mt *mtest.T) {
			logs.Reset()
			mt.AddMockResponses(failure(11000))
			tc.create(mt.DB)
			check(mt, tc.module, "failed", "createIndexes")
		})
	}
	for _, code := range []int32{68, 85, 86} {
		mt.Run("index_conflict_"+strconv.Itoa(int(code)), func(mt *mtest.T) {
			logs.Reset()
			mt.AddMockResponses(failure(code))
			err := ensureIndexes(mt.Coll, []mongo.IndexModel{{Keys: bson.D{{Key: "label", Value: 1}}}})
			require.True(mt, err == nil, "index definition conflict should remain compatible")
			check(mt, "index_helper", "conflict", "createIndexes")
		})
	}
	mt.Run("worker_log_create", func(mt *mtest.T) {
		logs.Reset()
		mt.AddMockResponses(failure(2))
		require.False(mt, NewWorkerLogModel(mt.DB).pageIndexesOK)
		check(mt, "WorkerLog", "失败", "createIndexes")
	})
	mt.Run("worker_log_legacy_ttl", func(mt *mtest.T) {
		logs.Reset()
		mt.AddMockResponses(success, failure(2))
		require.True(mt, NewWorkerLogModel(mt.DB).pageIndexesOK)
		check(mt, "WorkerLog", "TTL", "createIndexes", "dropIndexes")
	})

	// 仅用模拟驱动验证存储错误。证书索引失败时直接返回，
	// JSFinder 的现有行为是记录索引失败后继续尝试写入。
	for _, operation := range []string{"EnsureIndexes", "UpsertMany"} {
		mt.Run("cert_"+operation, func(mt *mtest.T) {
			logs.Reset()
			commands := []string{"createIndexes"}
			if operation == "EnsureIndexes" {
				mt.AddMockResponses(failure(11000))
			} else {
				mt.AddMockResponses(success, writeFailure)
				commands = append(commands, "update")
			}
			err := NewCertWriteService(mt.DB).SaveCerts(mt.Context(), "fixture", []*ScannerCert{{}})
			require.True(mt, mongo.IsDuplicateKeyError(err), "expected original duplicate-key error")
			check(mt, "CertWriteService", operation, commands...)
		})
		mt.Run("jsfinder_"+operation, func(mt *mtest.T) {
			logs.Reset()
			mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".jsfinder", mtest.FirstBatch))
			if operation == "EnsureIndexes" {
				mt.AddMockResponses(failure(11000), success)
			} else {
				mt.AddMockResponses(success, writeFailure)
			}
			err := NewJSFinderWriteService(mt.DB).SaveResults(mt.Context(), "fixture", []*ScannerJSFinderResult{{}})
			if operation == "EnsureIndexes" {
				require.True(mt, err == nil, "expected fallback write to succeed")
			} else {
				require.True(mt, mongo.IsDuplicateKeyError(err), "expected original duplicate-key error")
			}
			check(mt, "JSFinderWriteService", operation, "listIndexes", "createIndexes", "update")
		})
	}
}
