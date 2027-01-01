package pkg

import (
	"encoding"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"time"

	"cscan/internal/logprivacy"

	"github.com/zeromicro/go-zero/core/logx"
)

// filteredLogWriter 包装 logx.Writer，过滤掉指定的高频轮询 access log
// 用于抑制 Worker 轮询接口（task/check、heartbeat、control）在空闲时产生的大量日志脏数据
type filteredLogWriter struct {
	alert, debug, err, info, severe, slow, stack, stat logStream

	delegate     logx.Writer
	filterSubstr []string // 日志消息包含任一子串则被过滤（仅过滤 Info/Stat 级别）
}

// NewFilteredLogWriter 创建一个过滤日志写入器
// delegate: 底层实际写入的 logx.Writer
// filterSubstr: 需要过滤的日志消息子串列表
func NewFilteredLogWriter(delegate logx.Writer, filterSubstr []string) logx.Writer {
	return &filteredLogWriter{
		delegate:     delegate,
		filterSubstr: filterSubstr,
	}
}

func (f *filteredLogWriter) shouldFilter(v any) bool {
	msg, ok := v.(string)
	if !ok {
		return false
	}
	for _, substr := range f.filterSubstr {
		if strings.Contains(msg, substr) {
			return true
		}
	}
	return false
}

// Rebuild structured values rather than passing the original objects to a
// delegate which may invoke Error, String or custom serialization methods.
// Bound both nesting and fan-out, including cycles and shared subtrees.
type logTree struct {
	left int
	path [12]uintptr
}

// Keep block boundaries local to each writer and level. An unrelated
// debug event must not interrupt a private block in an error log.
type logStream struct {
	mu    sync.Mutex
	block logprivacy.PrivateBlock
}

func (s *logStream) omit(msg string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.block.ContainsRecord(msg)
}

func (s *logStream) value(v any) any {
	raw := reflect.ValueOf(v)
	// Inspect named strings too, without invoking application methods.
	if raw.Kind() == reflect.String && s.omit(raw.String()) {
		return logprivacy.Omitted
	}
	if msg, ok := v.(string); ok {
		return logprivacy.Text(msg)
	}
	tree := logTree{left: 512}
	return tree.value(raw, 0)
}

func safeLogFields(fields []logx.LogField) []logx.LogField {
	if len(fields) == 0 {
		return nil
	}
	out := make([]logx.LogField, len(fields))
	tree := logTree{left: 512}
	var context logContext
	for i, field := range fields {
		out[i].Key, out[i].Value = tree.field(field.Key, reflect.ValueOf(field.Value), 0)
		context.observe(out[i].Key, out[i].Value)
	}
	if context.HideValues || context.HideConfig || context.webhook {
		for i := range out {
			if context.hide(out[i].Key) {
				out[i].Value = logprivacy.Omitted
			}
		}
	}
	return out
}

func (t *logTree) field(key string, v reflect.Value, depth int) (string, any) {
	if t.left <= 0 {
		return logprivacy.Text(key), logprivacy.Omitted
	}
	if logprivacy.IsSensitive(key) {
		t.left--
		return logprivacy.Omitted, logprivacy.Omitted
	}
	if logprivacy.SensitiveField(key) {
		t.left--
		return key, logprivacy.Omitted
	}
	return key, t.value(v, depth)
}

// A credential label and its value may be separate siblings in either order.
// A webhook marker only affects headers and URLs in that same object.
type logContext struct {
	logprivacy.CredentialAttributes
	webhook bool
}

func (c *logContext) observe(key string, value any) {
	label, _ := value.(string)
	fields, array := value.([]any)
	c.Observe(key, label, value != nil && (!array || len(fields) > 0))
	switch strings.ToLower(strings.TrimSpace(key)) {
	case "key", "name":
		if logprivacy.WebhookField(label) {
			c.webhook = true
		}
	case "url":
		// A provider URL may be the only marker. The value has already
		// been filtered, so protect its sibling headers as well.
		if label == logprivacy.Omitted {
			c.webhook = true
		}
	case "type", "kind", "channel", "provider":
		if strings.EqualFold(strings.TrimSpace(label), "webhook") {
			c.webhook = true
		}
	default:
		if !c.webhook && logprivacy.WebhookField(key) {
			c.webhook = true
		}
	}
}

func (c logContext) hide(key string) bool {
	key = strings.TrimSpace(key)
	return c.HideValues && logprivacy.ValueField(key) ||
		c.HideConfig && logprivacy.ConfigField(key) ||
		c.webhook && (strings.EqualFold(key, "headers") || strings.EqualFold(key, "url"))
}

func safeLogObject(out map[string]any) map[string]any {
	var context logContext
	for key, value := range out {
		context.observe(key, value)
	}
	if context.HideValues || context.HideConfig || context.webhook {
		for key := range out {
			if context.hide(key) {
				out[key] = logprivacy.Omitted
			}
		}
	}
	return out
}

func (t *logTree) value(v reflect.Value, depth int) any {
	if t.left <= 0 || depth >= len(t.path) {
		return logprivacy.Omitted
	}
	t.left--
	if !v.IsValid() {
		return nil
	}
	if !v.CanInterface() {
		return logprivacy.Omitted
	}
	t.path[depth] = 0
	switch v.Kind() {
	case reflect.Interface:
		return t.value(v.Elem(), depth+1)
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if v.IsNil() {
			return nil
		}
		ptr := v.Pointer()
		for _, ancestor := range t.path[:depth] {
			if ptr == ancestor {
				return logprivacy.Omitted
			}
		}
		t.path[depth] = ptr
	}
	switch x := v.Interface().(type) {
	case error:
		return v.Type().String()
	case time.Time:
		return x.Format(time.RFC3339Nano)
	case time.Duration:
		return x.String()
	case logx.LogField:
		k, value := t.field(x.Key, reflect.ValueOf(x.Value), depth+1)
		return map[string]any{k: value}
	case logx.Sensitive, json.Marshaler, encoding.TextMarshaler, fmt.Stringer, fmt.Formatter:
		return logprivacy.Omitted
	}
	switch v.Kind() {
	case reflect.Pointer:
		return t.value(v.Elem(), depth+1)
	case reflect.String:
		return logprivacy.Text(v.String())
	case reflect.Bool:
		return v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return v.Uint()
	case reflect.Float32, reflect.Float64:
		if n := v.Float(); !math.IsInf(n, 0) && !math.IsNaN(n) {
			return n
		}
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String || v.Len() > t.left {
			return logprivacy.Omitted
		}
		out := make(map[string]any, v.Len())
		for it := v.MapRange(); it.Next(); {
			key, value := t.field(it.Key().String(), it.Value(), depth+1)
			out[key] = value
		}
		return safeLogObject(out)
	case reflect.Struct:
		if v.NumField() > t.left {
			return logprivacy.Omitted
		}
		out := make(map[string]any)
		for i := 0; i < v.NumField(); i++ {
			field := v.Type().Field(i)
			key, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if !field.IsExported() || key == "-" {
				continue
			}
			if key == "" {
				key = field.Name
			}
			bsonName, _, _ := strings.Cut(field.Tag.Get("bson"), ",")
			if t.left > 0 && (logprivacy.SensitiveField(field.Name) || logprivacy.SensitiveField(bsonName)) {
				t.left--
				out[logprivacy.Text(key)] = logprivacy.Omitted
				continue
			}
			key, value := t.field(key, v.Field(i), depth+1)
			out[key] = value
		}
		return safeLogObject(out)
	case reflect.Slice, reflect.Array:
		elem := v.Type().Elem().Kind()
		if elem == reflect.Uint8 || elem == reflect.Int32 || v.Len() > t.left {
			return logprivacy.Omitted
		}
		out := make([]any, v.Len())
		for i := range out {
			out[i] = t.value(v.Index(i), depth+1)
		}
		return out
	}
	return logprivacy.Omitted
}

func (f *filteredLogWriter) Alert(v any) {
	f.delegate.Alert(f.alert.value(v))
}

func (f *filteredLogWriter) Close() error {
	return f.delegate.Close()
}

func (f *filteredLogWriter) Debug(v any, fields ...logx.LogField) {
	f.delegate.Debug(f.debug.value(v), safeLogFields(fields)...)
}

func (f *filteredLogWriter) Error(v any, fields ...logx.LogField) {
	f.delegate.Error(f.err.value(v), safeLogFields(fields)...)
}

func (f *filteredLogWriter) Info(v any, fields ...logx.LogField) {
	if f.shouldFilter(v) {
		return
	}
	f.delegate.Info(f.info.value(v), safeLogFields(fields)...)
}

func (f *filteredLogWriter) Severe(v any) {
	f.delegate.Severe(f.severe.value(v))
}

func (f *filteredLogWriter) Slow(v any, fields ...logx.LogField) {
	f.delegate.Slow(f.slow.value(v), safeLogFields(fields)...)
}

func (f *filteredLogWriter) Stack(v any) {
	f.delegate.Stack(f.stack.value(v))
}

func (f *filteredLogWriter) Stat(v any, fields ...logx.LogField) {
	if f.shouldFilter(v) {
		return
	}
	f.delegate.Stat(f.stat.value(v), safeLogFields(fields)...)
}
