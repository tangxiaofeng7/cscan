package model

import (
	"context"
	"encoding/json"
	"strings"

	"cscan/internal/jsonform"
	"cscan/internal/logprivacy"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// PrivateSetting 用于共享管理记录。脱敏后的占位符也不能当作可回写的原文。
func PrivateSetting(value string) bool {
	value = strings.TrimSpace(value)
	return value == "****" || value == "[redacted]" || value == logprivacy.Omitted || ContainsCredential(value) || logprivacy.IsSensitive(value)
}

// RestrictedConfig 不改写原始 JSON。无法明确解析的配置不应通过共享页面或导出文件分发。
func RestrictedConfig(raw string) bool {
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	fields, ok := jsonform.Object(decoder)
	return !ok || privateConfigValue(fields)
}

func privateConfigValue(value any) bool {
	switch v := value.(type) {
	case string:
		return PrivateSetting(v)
	case []any:
		for _, item := range v {
			if privateConfigValue(item) {
				return true
			}
		}
	case map[string]any:
		var attributes logprivacy.CredentialAttributes
		for key, item := range v {
			label, _ := item.(string)
			items, list := item.([]any)
			attributes.Observe(key, label, item != nil && (!list || len(items) > 0))
			if PrivateSetting(key) || logprivacy.SensitiveField(key) || privateConfigValue(item) {
				return true
			}
		}
		for key := range v {
			if attributes.HideValues && logprivacy.ValueField(key) || attributes.HideConfig && logprivacy.ConfigField(key) {
				return true
			}
		}
	}
	return false
}

// 有筛选条件时，在统计和分页之前排除受限记录，避免通过搜索结果数量推断隐藏内容。
// 游标按原顺序逐条读取，只保留所请求的一页。
func publicSearchPage[T any](ctx context.Context, coll *mongo.Collection, filter bson.M, order bson.D, page, size int, restricted func(*T) bool) ([]T, int64, error) {
	cursor, err := coll.Find(ctx, filter, options.Find().SetSort(order))
	if err != nil {
		return nil, 0, err
	}
	defer cursor.Close(ctx)
	var total int64
	var items []T
	for cursor.Next(ctx) {
		var row T
		if err := cursor.Decode(&row); err != nil {
			return nil, 0, err
		}
		if restricted(&row) {
			continue
		}
		if size == 0 || total/int64(size) == int64(page-1) {
			items = append(items, row)
		}
		total++
	}
	if err := cursor.Err(); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}
