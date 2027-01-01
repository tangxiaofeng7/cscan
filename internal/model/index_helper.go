package model

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"slices"
	"sync"
	"time"
	"weak"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/mongo"
)

var indexOnce sync.Map

type indexKey struct {
	db          weak.Pointer[mongo.Database]
	name        string
	definitions string
}

type indexAttempt struct {
	once sync.Once
	err  error
}

// ensureIndexes 创建索引。
// 同一库、集合和索引定义共享本次结果，失败和兼容的旧定义冲突均不缓存。
func ensureIndexes(coll *mongo.Collection, indexes []mongo.IndexModel) error {
	definitions, err := json.Marshal(indexes)
	if err != nil {
		return err
	}
	key := indexKey{weak.Make(coll.Database()), coll.Name(), string(definitions)}
	value, _ := indexOnce.LoadOrStore(key, &indexAttempt{})
	attempt := value.(*indexAttempt)
	attempt.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// 驱动补写 Options.Name 时不应修改并发请求共享的定义。
		indexes = slices.Clone(indexes)
		for i := range indexes {
			if indexes[i].Options != nil {
				opts := *indexes[i].Options
				indexes[i].Options = &opts
			}
		}
		_, err := coll.Indexes().CreateMany(ctx, indexes)
		if err != nil {
			indexOnce.Delete(key)
			if isIndexConflictError(err) {
				logx.Infof("[index_helper] index conflict for %s, skip: %T", coll.Name(), err)
				return
			}
			attempt.err = err
			return
		}
		// 缓存不能延长数据库连接的生命周期。
		runtime.AddCleanup(coll.Database(), func(k indexKey) { indexOnce.Delete(k) }, key)
	})
	return attempt.err
}

// isIndexConflictError 判断是否为索引定义冲突类错误（已存在或选项冲突）。
// 使用 mongo.CommandError 错误码判断，避免字符串匹配误判真实数据冲突。
// 注意: 11000 (DuplicateKey) 是数据层重复值错误，不是索引定义冲突 ——
// 新增唯一索引含旧重复数据时应失败而非静默跳过，否则将失去唯一性保证。
// 参考 MongoDB 错误码：IndexAlreadyExists=68, IndexOptionsConflict=85,
// IndexKeySpecsConflict=86, DuplicateKey=11000
func isIndexConflictError(err error) bool {
	if err == nil {
		return false
	}
	// MongoDB 驱动 CommandError
	var cmdErr mongo.CommandError
	if errors.As(err, &cmdErr) {
		switch cmdErr.Code {
		case 68, 85, 86: // IndexAlreadyExists / IndexOptionsConflict / IndexKeySpecsConflict
			return true
		}
	}
	// WriteException 中 11000 (DuplicateKey) 表示数据层冲突,不应跳过
	return false
}
