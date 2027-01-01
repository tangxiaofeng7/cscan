package logic

import (
	"math"

	"go.mongodb.org/mongo-driver/bson"
)

const (
	defaultListPage     = 1
	defaultListPageSize = 10
	maxListPageSize     = 100
)

// normalizeListPage enforces the bounded pagination contract exposed by HTTP
// detail-list endpoints. It intentionally does not use model.NormalizePage,
// whose zero values retain the internal "unpaged" meaning.
func normalizeListPage(page, pageSize int) (int, int) {
	if page <= 0 {
		page = defaultListPage
	}
	if pageSize <= 0 {
		pageSize = defaultListPageSize
	} else if pageSize > maxListPageSize {
		pageSize = maxListPageSize
	}
	// 避免极大页码使 (page-1)*pageSize 回绕到首页或负数。
	return min(page, math.MaxInt/pageSize), pageSize
}

// pageSlice bounds an in-memory HTTP list before multiplying an untrusted
// page number. Empty pages serialize as [] even when the input is nil.
func pageSlice[T any](items []T, page, size int) []T {
	page, size = normalizeListPage(page, size)
	if len(items) == 0 || page-1 > (len(items)-1)/size {
		return []T{}
	}
	start := (page - 1) * size
	return items[start : start+min(size, len(items)-start)]
}

// appendBSONAndCondition adds a condition without overwriting an existing host,
// query, or technology expression already present in the filter.
func appendBSONAndCondition(filter bson.M, condition bson.M) {
	if existing, ok := filter["$and"]; ok {
		switch values := existing.(type) {
		case []bson.M:
			filter["$and"] = append(values, condition)
		case bson.A:
			filter["$and"] = append(values, condition)
		default:
			filter["$and"] = bson.A{existing, condition}
		}
		return
	}
	filter["$and"] = []bson.M{condition}
}
