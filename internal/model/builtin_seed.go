package model

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// key 是出厂标识，match 用来识别旧库中的同名记录。doc 只用于首次插入。
type builtinSeed struct {
	key   string
	match bson.M
	doc   any
	id    *primitive.ObjectID
}

type builtinReceipt struct {
	Key      string             `bson:"_id"`
	Reserved primitive.ObjectID `bson:"reserved"`
}

// seedBuiltins 在业务集合之外记录初始化历史，改名和删除后仍保留。
// 多实例同时启动或中途退出时，未完成的项复用同一个预留 ID。
// 收据只含标识和完成标记，不保存字典、规则或其他配置正文。
func seedBuiltins(ctx context.Context, coll *mongo.Collection, seeds []builtinSeed) (int, error) {
	if len(seeds) == 0 {
		return 0, nil
	}
	history := coll.Database().Collection("builtin_seed_history")
	byKey := make(map[string]builtinSeed, len(seeds))
	keys := make([]string, 0, len(seeds))
	reserve := make([]mongo.WriteModel, 0, len(seeds))
	for _, seed := range seeds {
		key := coll.Name() + ":" + seed.key
		if _, exists := byKey[key]; exists {
			continue
		}
		byKey[key] = seed
		keys = append(keys, key)
		reserve = append(reserve, mongo.NewUpdateOneModel().SetUpsert(true).
			SetFilter(bson.M{"_id": key}).
			SetUpdate(bson.M{"$setOnInsert": bson.M{"reserved": primitive.NewObjectID()}}))
	}
	if _, err := writeSeedBatch(ctx, history, reserve); err != nil {
		return 0, fmt.Errorf("reserve builtin identities: %w", err)
	}
	pending := bson.M{"_id": bson.M{"$in": keys}, "done": bson.M{"$ne": true}}
	cur, err := history.Find(ctx, pending)
	if err != nil {
		return 0, err
	}
	var receipts []builtinReceipt
	if err := cur.All(ctx, &receipts); err != nil || len(receipts) == 0 {
		return 0, err
	}
	writes := make([]mongo.WriteModel, 0, len(receipts))
	for _, receipt := range receipts {
		seed := byKey[receipt.Key]
		if receipt.Reserved.IsZero() {
			return 0, fmt.Errorf("invalid builtin identity for %s", coll.Name())
		}
		*seed.id = receipt.Reserved
		match := bson.M{"$or": bson.A{bson.M{"_id": receipt.Reserved}, seed.match}}
		writes = append(writes, mongo.NewUpdateOneModel().SetUpsert(true).
			SetFilter(match).SetUpdate(bson.M{"$setOnInsert": seed.doc}))
	}
	// 失败的批次保留待重试标记。再次写入仅匹配已存在的记录，不改其中任何字段。
	inserted, err := writeSeedBatch(ctx, coll, writes)
	if err != nil {
		return 0, fmt.Errorf("initialize %s: %w", coll.Name(), err)
	}
	_, err = history.UpdateMany(ctx, pending, bson.M{"$set": bson.M{"done": true}})
	return inserted, err
}

// 两个启动进程可能同时执行未命中的 upsert。只在原条件已可读时接受
// 另一进程的写入。按顺序执行，冲突之后的指令尚未执行，需继续提交。
func writeSeedBatch(ctx context.Context, coll *mongo.Collection, writes []mongo.WriteModel) (int, error) {
	inserted := 0
	for len(writes) > 0 {
		result, err := coll.BulkWrite(ctx, writes, options.BulkWrite().SetOrdered(true))
		if result != nil {
			inserted += int(result.UpsertedCount)
		}
		if err == nil {
			break
		}
		var failure mongo.BulkWriteException
		if !errors.As(err, &failure) || failure.WriteConcernError != nil ||
			len(failure.WriteErrors) != 1 || !mongo.IsDuplicateKeyError(err) {
			return inserted, err
		}
		i := failure.WriteErrors[0].Index
		filter := writes[i].(*mongo.UpdateOneModel).Filter
		if check := coll.FindOne(ctx, filter, options.FindOne().SetProjection(bson.M{"_id": 1})).Err(); check != nil {
			return inserted, err
		}
		writes = writes[i+1:]
	}
	return inserted, nil
}
