package model

import (
	"context"
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

var (
	ErrProxyInvalid  = errors.New("invalid proxy settings")
	ErrProxyConflict = errors.New("proxy settings changed")
	errProxyPassword = errors.New("proxy credential unavailable")
	proxyLabel       = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	proxyConfigID    = primitive.ObjectID{11: 1} // 单例，防止首次保存并发插入
)

const (
	// ProxyHistoryCap 单例文档内保留的变更与审计记录条数。
	ProxyHistoryCap = 200

	ProxyOutcomeSuccess  = "success"
	ProxyOutcomeInvalid  = "invalid"
	ProxyOutcomeConflict = "conflict"
)

type ProxyConfig struct {
	Revision int64 `bson:"revision" json:"revision"`
	// ScanRoute 为 nil 表示扫描出口未启用，该字段出现之前写入的文档同样如此。
	ScanRoute *ProxyScanRoute     `bson:"scan_route" json:"scanRoute,omitempty"`
	Nodes     []ProxyNode         `bson:"nodes" json:"nodes"`
	History   []ProxyHistoryEvent `bson:"history,omitempty" json:"-"`
}

// ProxyScanPhases 可选择经代理的扫描阶段，顺序与任务执行一致。
var ProxyScanPhases = []string{"domainscan", "portscan", "portidentify", "fingerprint", "brutescan", "dirscan", "jsfinder", "poc"}

// ProxyScanRoute 扫描出口：启用后 Worker 的扫描流量在所选节点间轮询，只有勾选的阶段经代理发出。
type ProxyScanRoute struct {
	Enabled bool     `bson:"enabled" json:"enabled"`
	NodeIDs []string `bson:"node_ids" json:"nodeIds"`
	// Phases 为经代理的扫描阶段；该字段出现之前写入的文档为 nil，表示全部阶段。
	Phases []string `bson:"phases,omitempty" json:"phases,omitempty"`
}

// ProxiedPhases 返回经代理的扫描阶段。
func (r *ProxyScanRoute) ProxiedPhases() []string {
	if r == nil || r.Phases == nil {
		return slices.Clone(ProxyScanPhases)
	}
	return r.Phases
}

// Proxies 报告给定阶段中是否有经代理的阶段。
func (r *ProxyScanRoute) Proxies(phases ...string) bool {
	if r == nil {
		return false
	}
	for _, phase := range phases {
		if r.Phases == nil || slices.Contains(r.Phases, phase) {
			return true
		}
	}
	return false
}

type ProxyHistoryEvent struct {
	At        time.Time     `bson:"at" json:"at"`
	ActorID   string        `bson:"actor_id" json:"actorId"`
	ActorName string        `bson:"actor_name" json:"actorName"`
	IP        string        `bson:"ip" json:"ip"`
	Outcome   string        `bson:"outcome" json:"outcome"`
	Revision  int64         `bson:"revision" json:"revision"`
	Changes   []ProxyChange `bson:"changes,omitempty" json:"changes,omitempty"`
}

// ProxyChange 一处变更。Target 为 node:<id> 或 scan，旧记录中还可能有 notify；Fields 为 字段 → [旧值, 新值]。
// 密码只记为 "set"，任何凭据都不会进入变更记录。
type ProxyChange struct {
	Target string           `bson:"target" json:"target"`
	Name   string           `bson:"name" json:"name"`
	Action string           `bson:"action" json:"action"`
	Fields map[string][]any `bson:"fields,omitempty" json:"fields,omitempty"`
}

// ProxyFieldPairs 为新增或删除的节点生成 [空, 值] 或 [值, 空] 的字段表。
func ProxyFieldPairs(fields map[string]any, added bool) map[string][]any {
	pairs := make(map[string][]any, len(fields))
	for name, value := range fields {
		if added {
			pairs[name] = []any{nil, value}
		} else {
			pairs[name] = []any{value, nil}
		}
	}
	return pairs
}

type ProxyNode struct {
	ID              string `bson:"id" json:"id"`
	Name            string `bson:"name" json:"name"`
	Protocol        string `bson:"protocol" json:"protocol"`
	Host            string `bson:"host" json:"host"`
	Port            int    `bson:"port" json:"port"`
	Username        string `bson:"username" json:"username"`
	Enabled         bool   `bson:"enabled" json:"enabled"`
	Remark          string `bson:"remark" json:"remark"`
	Ciphertext      []byte `bson:"password,omitempty" json:"-"`
	PasswordVersion int    `bson:"password_version,omitempty" json:"-"`
}

func (n *ProxyNode) Normalize() {
	n.Name = strings.TrimSpace(n.Name)
	n.Host = strings.ToLower(strings.TrimSpace(n.Host))
	n.Username = strings.TrimSpace(n.Username)
	n.Remark = strings.TrimSpace(n.Remark)
	if host, ok := strings.CutPrefix(n.Host, "["); ok && strings.HasSuffix(host, "]") {
		host = strings.TrimSuffix(host, "]")
		if ip, err := netip.ParseAddr(host); err == nil && ip.Is6() {
			n.Host = ip.String()
		}
	}
}

func (n ProxyNode) valid() bool {
	id, err := primitive.ObjectIDFromHex(n.ID)
	if err != nil || id.Hex() != n.ID || strings.TrimSpace(n.Name) == "" || utf8.RuneCountInString(n.Name) > 64 ||
		n.Port < 1 || n.Port > 65535 || len(n.Host) > 253 || utf8.RuneCountInString(n.Remark) > 256 ||
		strings.Contains(n.Username, ":") || utf8.RuneCountInString(n.Username) > 128 || len(n.Username) > 255 ||
		strings.IndexFunc(n.Name+n.Username, unicode.IsControl) >= 0 || (n.Username == "" && len(n.Ciphertext) != 0) {
		return false
	}
	switch n.Protocol {
	case "http", "https", "socks5", "socks5h":
	case "socks4":
		// 兼容旧导入清单，仅登记，不作为可用出口。
		if n.Enabled {
			return false
		}
	default:
		return false
	}
	if addr, err := netip.ParseAddr(n.Host); err == nil {
		return addr.Zone() == ""
	}
	if strings.Trim(n.Host, "0123456789.") == "" {
		return false
	}
	for label := range strings.SplitSeq(n.Host, ".") {
		if !proxyLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func (c ProxyConfig) valid() bool {
	if c.Nodes == nil {
		return false
	}
	byID, names := make(map[string]ProxyNode), make(map[string]bool)
	for _, n := range c.Nodes {
		name := strings.ToLower(n.Name)
		if !n.valid() || byID[n.ID].ID != "" || names[name] {
			return false
		}
		byID[n.ID], names[name] = n, true
	}
	return c.ScanRoute.valid(byID)
}

// valid 要求成员节点存在且不重复；启用出口时成员不能为空，且每个成员都已启用。
func (r *ProxyScanRoute) valid(byID map[string]ProxyNode) bool {
	if r == nil {
		return true
	}
	if r.NodeIDs == nil || (r.Enabled && len(r.NodeIDs) == 0) || !validScanPhases(r.Phases) {
		return false
	}
	seen := make(map[string]bool, len(r.NodeIDs))
	for _, id := range r.NodeIDs {
		if seen[id] {
			return false
		}
		node, ok := byID[id]
		if !ok || node.Protocol == "socks4" || (r.Enabled && !node.Enabled) {
			return false
		}
		seen[id] = true
	}
	return true
}

// validScanPhases 要求显式给出的阶段非空且不重复；未列出的阶段直连。
func validScanPhases(phases []string) bool {
	if phases == nil {
		return true
	}
	seen := make(map[string]bool, len(phases))
	for _, phase := range phases {
		if phase == "" || seen[phase] {
			return false
		}
		seen[phase] = true
	}
	return len(seen) > 0
}

// 密码绑定到节点和认证目标，改名或修改备注不会使密文失效。
func (n ProxyNode) credentialTarget() string {
	return strings.Join([]string{n.ID, n.Protocol, n.Host, strconv.Itoa(n.Port), n.Username}, "\x00")
}

func (n *ProxyNode) KeepPassword(previous ProxyNode) error {
	if len(previous.Ciphertext) != 0 && previous.credentialTarget() != n.credentialTarget() {
		return ErrProxyInvalid
	}
	n.Ciphertext, n.PasswordVersion = previous.Ciphertext, previous.PasswordVersion
	return nil
}

// SetPassword 加密保存密码。逗号不会被 URL 转义，而 nuclei 把 -proxy 当作逗号分隔的列表，因此不能出现在密码里。
func (p ProxyPasswords) SetPassword(n *ProxyNode, password string) error {
	if n.Username == "" || password == "" || len(password) > 255 || strings.Contains(password, ",") {
		return ErrProxyInvalid
	}
	if p.write == nil {
		return errProxyPassword
	}
	aead, err := p.write()
	if err != nil {
		return errProxyPassword
	}
	n.PasswordVersion = p.version
	n.Ciphertext = aead.Seal(nil, nil, []byte(password), []byte(n.credentialTarget()))
	return nil
}

func (p ProxyPasswords) Password(n ProxyNode) (string, error) {
	if len(n.Ciphertext) == 0 {
		return "", nil
	}
	aead, err := p.reader(n.PasswordVersion)
	if err != nil {
		return "", errProxyPassword
	}
	plain, err := aead.Open(nil, nil, n.Ciphertext, []byte(n.credentialTarget()))
	if err != nil {
		return "", errProxyPassword
	}
	return string(plain), nil
}

func LoadProxyConfig(ctx context.Context, db *mongo.Database) (ProxyConfig, error) {
	// 变更与审计记录只在查看历史时读取，任务加载配置时不随文档传输。
	raw, err := db.Collection("proxy_config").FindOne(ctx, bson.M{"_id": proxyConfigID},
		options.FindOne().SetProjection(bson.M{"history": 0})).Raw()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return ProxyConfig{Nodes: []ProxyNode{}}, nil
	}
	if err != nil {
		return ProxyConfig{}, err
	}
	var cfg ProxyConfig
	// 新文档总是写入 scan_route（可为 null）。更早的文档只有旧通知字段，
	// 只用它识别旧格式，不能把两者都缺失的损坏文档当成默认配置。
	_, legacy := raw.Lookup("notify_node_id").StringValueOK()
	if (raw.Lookup("scan_route").Type == 0 && !legacy) ||
		bson.Unmarshal(raw, &cfg) != nil || cfg.Revision < 1 || !cfg.valid() {
		return ProxyConfig{}, errors.New("stored proxy settings invalid")
	}
	return cfg, nil
}

// SaveProxyConfig 以版本号为条件写入配置；event 随同一次更新追加到历史，二者同成同败。
// 旧文档的订阅资料（catalog）随保存一并清除。
func SaveProxyConfig(ctx context.Context, db *mongo.Database, cfg ProxyConfig, event *ProxyHistoryEvent) (ProxyConfig, error) {
	if cfg.Revision < 0 || cfg.Revision >= 1<<53-1 || !cfg.valid() {
		return ProxyConfig{}, ErrProxyInvalid
	}
	filter := bson.M{"_id": proxyConfigID, "revision": cfg.Revision}
	cfg.Revision++
	now := time.Now()
	update := bson.M{
		"$set":         bson.M{"revision": cfg.Revision, "scan_route": cfg.ScanRoute, "nodes": cfg.Nodes, "update_time": now},
		"$unset":       bson.M{"notify_node_id": "", "catalog": ""},
		"$setOnInsert": bson.M{"create_time": now},
	}
	if event != nil {
		record := *event
		record.At, record.Revision = now, cfg.Revision
		update["$push"] = historyPush(record)
	}
	result, err := db.Collection("proxy_config").UpdateOne(ctx, filter, update, options.Update().SetUpsert(cfg.Revision == 1))
	if mongo.IsDuplicateKeyError(err) || (err == nil && result.MatchedCount == 0 && result.UpsertedCount == 0) {
		return ProxyConfig{}, ErrProxyConflict
	}
	if err != nil {
		return ProxyConfig{}, err
	}
	return cfg, nil
}

func historyPush(event ProxyHistoryEvent) bson.M {
	return bson.M{"history": bson.M{"$each": bson.A{event}, "$slice": -ProxyHistoryCap}}
}

// AppendProxyHistory 记录未成功的保存尝试；文档尚不存在时没有可挂靠的配置，不创建。
func AppendProxyHistory(ctx context.Context, db *mongo.Database, event ProxyHistoryEvent) error {
	event.At = time.Now()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	_, err := db.Collection("proxy_config").UpdateOne(ctx, bson.M{"_id": proxyConfigID}, bson.M{"$push": historyPush(event)})
	return err
}

// LoadProxyHistory 按时间倒序返回一页记录；outcome 为空时不过滤。配置尚未保存过时返回空页。
func LoadProxyHistory(ctx context.Context, db *mongo.Database, page, size int, outcome string) ([]ProxyHistoryEvent, int, error) {
	history := bson.M{"$ifNull": bson.A{"$history", bson.A{}}}
	pipeline := mongo.Pipeline{{{Key: "$match", Value: bson.M{"_id": proxyConfigID}}}}
	var list any = history
	if outcome != "" {
		pipeline = append(pipeline, bson.D{{Key: "$addFields", Value: bson.M{"list": bson.M{
			"$filter": bson.M{"input": history, "cond": bson.M{"$eq": bson.A{"$$this.outcome", outcome}}}}}}})
		list = "$list"
	}
	var result struct {
		Total int                 `bson:"total"`
		List  []ProxyHistoryEvent `bson:"list"`
	}
	pipeline = append(pipeline, bson.D{{Key: "$project", Value: bson.M{
		"total": bson.M{"$size": list},
		"list":  bson.M{"$slice": bson.A{bson.M{"$reverseArray": list}, (page - 1) * size, size}},
	}}})
	cursor, err := db.Collection("proxy_config").Aggregate(ctx, pipeline)
	if err != nil {
		return nil, 0, err
	}
	defer cursor.Close(ctx)
	if !cursor.Next(ctx) {
		return []ProxyHistoryEvent{}, 0, cursor.Err()
	}
	if err := cursor.Decode(&result); err != nil {
		return nil, 0, err
	}
	if result.List == nil {
		result.List = []ProxyHistoryEvent{}
	}
	return result.List, result.Total, nil
}
