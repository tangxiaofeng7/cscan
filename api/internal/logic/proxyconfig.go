package logic

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"cscan/api/internal/svc"
	"cscan/internal/logprivacy"
	"cscan/internal/model"

	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
)

var (
	ErrProxyInvalid  = model.ErrProxyInvalid
	ErrProxyConflict = model.ErrProxyConflict
)

var proxyHistoryOutcomes = []string{"", model.ProxyOutcomeSuccess, model.ProxyOutcomeInvalid, model.ProxyOutcomeConflict}

type ProxyConfigRequest struct {
	Revision  *int64              `json:"revision"`
	ScanRoute *ProxyScanRouteEdit `json:"scanRoute,omitempty"`
	Nodes     []ProxyNodeEdit     `json:"nodes"`
}

// ProxyScanRouteEdit 请求中省略 scanRoute 表示保持当前选择，省略 phases 表示保持当前阶段。
type ProxyScanRouteEdit struct {
	Enabled bool     `json:"enabled"`
	NodeIDs []string `json:"nodeIds"`
	Phases  []string `json:"phases,omitempty"`
}

type ProxyConfigSnapshot struct {
	Revision  int64              `json:"revision"`
	ScanRoute ProxyScanRouteView `json:"scanRoute"`
	Nodes     []ProxyNodeView    `json:"nodes"`
}

type ProxyNodeEdit struct {
	model.ProxyNode
	Password      string `json:"password,omitempty"`
	ClearPassword bool   `json:"clearPassword,omitempty"`
}

type ProxyScanRouteView struct {
	Enabled bool     `json:"enabled"`
	NodeIDs []string `json:"nodeIds"`
	Phases  []string `json:"phases"`
}

type ProxyNodeView struct {
	model.ProxyNode
	HasPassword bool `json:"hasPassword"`
}

// ProxyActor 发起保存的管理员，由处理器从会话中取得。
type ProxyActor struct {
	ID, Name, IP string
}

type ProxyHistoryRequest struct {
	Page     int    `json:"page"`
	PageSize int    `json:"pageSize"`
	Outcome  string `json:"outcome,omitempty"`
}

type ProxyHistoryPage struct {
	Total int                       `json:"total"`
	List  []model.ProxyHistoryEvent `json:"list"`
}

// Valid 限制分页范围与结果筛选值。
func (r ProxyHistoryRequest) Valid() bool {
	return r.Page >= 1 && r.Page <= 1_000_000 && r.PageSize >= 1 && r.PageSize <= 50 && slices.Contains(proxyHistoryOutcomes, r.Outcome)
}

func proxySnapshot(cfg model.ProxyConfig) ProxyConfigSnapshot {
	rows := make([]ProxyNodeView, len(cfg.Nodes))
	for i, n := range cfg.Nodes {
		hasPassword := len(n.Ciphertext) != 0
		n.Ciphertext, n.PasswordVersion = nil, 0
		n.Name = proxyDisplay(n.Name, n.ID)
		n.Username = proxyDisplay(n.Username, n.ID)
		n.Remark = proxyDisplay(n.Remark, n.ID)
		rows[i] = ProxyNodeView{ProxyNode: n, HasPassword: hasPassword}
	}
	view := ProxyScanRouteView{NodeIDs: []string{}, Phases: cfg.ScanRoute.ProxiedPhases()}
	if cfg.ScanRoute != nil {
		view.Enabled = cfg.ScanRoute.Enabled
		if cfg.ScanRoute.NodeIDs != nil {
			view.NodeIDs = cfg.ScanRoute.NodeIDs
		}
	}
	return ProxyConfigSnapshot{Revision: cfg.Revision, ScanRoute: view, Nodes: rows}
}

func GetProxyConfig(ctx context.Context, db *mongo.Database) (ProxyConfigSnapshot, error) {
	cfg, err := model.LoadProxyConfig(ctx, db)
	if err != nil {
		return ProxyConfigSnapshot{}, err
	}
	return proxySnapshot(cfg), nil
}

func SaveProxyConfig(ctx context.Context, s *svc.ServiceContext, req ProxyConfigRequest, actor ProxyActor) (ProxyConfigSnapshot, error) {
	// 格式不全的请求没有可记录的内容，也不触碰存储。
	if req.Revision == nil || *req.Revision < 0 || req.Nodes == nil ||
		(req.ScanRoute != nil && req.ScanRoute.NodeIDs == nil) {
		return ProxyConfigSnapshot{}, ErrProxyInvalid
	}
	actor = actor.clean()
	snapshot, err := saveProxyConfig(ctx, s.MongoDB, model.NewProxyPasswords(s.Config.Redis.Pass), req, actor)
	auditProxyRejection(ctx, s.MongoDB, actor, *req.Revision, err)
	return snapshot, err
}

func auditProxyRejection(ctx context.Context, db *mongo.Database, actor ProxyActor, revision int64, err error) {
	if errors.Is(err, ErrProxyInvalid) || errors.Is(err, ErrProxyConflict) {
		outcome := model.ProxyOutcomeInvalid
		if errors.Is(err, ErrProxyConflict) {
			outcome = model.ProxyOutcomeConflict
		}
		// 审计写入失败不改变已经得出的结论。
		_ = model.AppendProxyHistory(ctx, db, model.ProxyHistoryEvent{
			ActorID: actor.ID, ActorName: actor.Name, IP: actor.IP, Outcome: outcome, Revision: revision,
		})
	}
}

func saveProxyConfig(ctx context.Context, db *mongo.Database, passwords model.ProxyPasswords, req ProxyConfigRequest, actor ProxyActor) (ProxyConfigSnapshot, error) {
	current, err := model.LoadProxyConfig(ctx, db)
	if err != nil {
		return ProxyConfigSnapshot{}, err
	}
	if *req.Revision != current.Revision {
		return ProxyConfigSnapshot{}, ErrProxyConflict
	}
	route := current.ScanRoute
	if req.ScanRoute != nil {
		// 省略 phases 沿用当前阶段；请求里的阶段只接受目录内的值，拼写错误会让对应阶段静默直连。
		phases := req.ScanRoute.Phases
		if phases == nil && current.ScanRoute != nil {
			phases = current.ScanRoute.Phases
		}
		if slices.ContainsFunc(req.ScanRoute.Phases, func(phase string) bool { return !slices.Contains(model.ProxyScanPhases, phase) }) {
			return ProxyConfigSnapshot{}, ErrProxyInvalid
		}
		route = &model.ProxyScanRoute{Enabled: req.ScanRoute.Enabled, NodeIDs: req.ScanRoute.NodeIDs, Phases: phases}
	}
	previous := make(map[string]model.ProxyNode, len(current.Nodes))
	for _, node := range current.Nodes {
		previous[node.ID] = node
	}
	cfg := model.ProxyConfig{
		Revision: current.Revision, ScanRoute: route, Nodes: make([]model.ProxyNode, len(req.Nodes)),
	}
	for i, edit := range req.Nodes {
		node := edit.ProxyNode
		node.Normalize()
		if !restoreProxyFields(&node, previous[node.ID]) {
			return ProxyConfigSnapshot{}, ErrProxyInvalid
		}
		node.Ciphertext, node.PasswordVersion = nil, 0
		switch {
		case edit.ClearPassword && edit.Password != "":
			return ProxyConfigSnapshot{}, ErrProxyInvalid
		case edit.Password != "":
			err = passwords.SetPassword(&node, edit.Password)
		case !edit.ClearPassword:
			err = node.KeepPassword(previous[node.ID])
		}
		if err != nil {
			return ProxyConfigSnapshot{}, err
		}
		cfg.Nodes[i] = node
	}
	// 出口生效前确认成员凭据可以解开，无法读取时仍拒绝启用。
	if scanEnabled(route) {
		for _, node := range cfg.Nodes {
			if slices.Contains(route.NodeIDs, node.ID) {
				if _, err := passwords.Password(node); err != nil {
					return ProxyConfigSnapshot{}, ErrProxyInvalid
				}
			}
		}
	}
	return commitProxyConfig(ctx, db, current, cfg, actor)
}

func commitProxyConfig(ctx context.Context, db *mongo.Database, current, cfg model.ProxyConfig, actor ProxyActor) (ProxyConfigSnapshot, error) {
	event := model.ProxyHistoryEvent{ActorID: actor.ID, ActorName: actor.Name, IP: actor.IP, Outcome: model.ProxyOutcomeSuccess}
	event.Changes = proxyChanges(current, cfg)
	saved, err := model.SaveProxyConfig(ctx, db, cfg, &event)
	if err != nil {
		return ProxyConfigSnapshot{}, err
	}
	return proxySnapshot(saved), nil
}

// GetProxyHistory 按时间倒序返回配置的变更与审计记录。
func GetProxyHistory(ctx context.Context, db *mongo.Database, req ProxyHistoryRequest) (ProxyHistoryPage, error) {
	if !req.Valid() {
		return ProxyHistoryPage{}, ErrProxyInvalid
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	list, total, err := model.LoadProxyHistory(ctx, db, req.Page, req.PageSize, req.Outcome)
	if err != nil {
		return ProxyHistoryPage{}, err
	}
	// 历史文档可能含旧版网关的管理地址与凭据字段，只返回当前配置允许展示的内容。
	for i := range list {
		event := &list[i]
		actor := ProxyActor{ID: event.ActorID, Name: event.ActorName, IP: event.IP}.clean()
		event.ActorID, event.ActorName, event.IP = actor.ID, actor.Name, actor.IP
		if !slices.Contains(proxyHistoryOutcomes, event.Outcome) {
			event.Outcome = ""
		}
		redactProxyChanges(event.Changes)
	}
	return ProxyHistoryPage{Total: total, List: list}, nil
}

// clean 只保留可以安全写入审计记录的操作人信息。
func (a ProxyActor) clean() ProxyActor {
	if id, err := primitive.ObjectIDFromHex(a.ID); err != nil || id.IsZero() {
		a.ID = ""
	}
	if utf8.RuneCountInString(a.Name) > 64 || strings.IndexFunc(a.Name, unicode.IsControl) >= 0 || logprivacy.IsSensitive(a.Name) {
		a.Name = ""
	}
	if addr, err := netip.ParseAddr(a.IP); err == nil {
		a.IP = addr.Unmap().WithZone("").String()
	} else {
		a.IP = ""
	}
	return a
}

// proxyChanges 比较两次配置，只记录对外的字段；密码以 "set" 表示已保存。
func proxyChanges(before, after model.ProxyConfig) []model.ProxyChange {
	var changes []model.ProxyChange
	if scanEnabled(before.ScanRoute) != scanEnabled(after.ScanRoute) || !slices.Equal(scanIDs(before.ScanRoute), scanIDs(after.ScanRoute)) ||
		!slices.Equal(before.ScanRoute.ProxiedPhases(), after.ScanRoute.ProxiedPhases()) {
		fields := map[string][]any{
			"enabled": {scanEnabled(before.ScanRoute), scanEnabled(after.ScanRoute)},
			"nodes":   {scanNodeNames(before), scanNodeNames(after)},
		}
		if old, updated := before.ScanRoute.ProxiedPhases(), after.ScanRoute.ProxiedPhases(); !slices.Equal(old, updated) {
			fields["phases"] = []any{old, updated}
		}
		changes = append(changes, model.ProxyChange{Target: "scan", Action: "update", Fields: fields})
	}
	previous := make(map[string]model.ProxyNode, len(before.Nodes))
	for _, node := range before.Nodes {
		previous[node.ID] = node
	}
	for _, node := range after.Nodes {
		old, existed := previous[node.ID]
		delete(previous, node.ID)
		switch {
		case !existed:
			changes = append(changes, model.ProxyChange{Target: "node:" + node.ID, Name: node.Name, Action: "add", Fields: model.ProxyFieldPairs(nodeFields(node), true)})
		case len(changedFields(old, node)) > 0:
			changes = append(changes, model.ProxyChange{Target: "node:" + node.ID, Name: node.Name, Action: "update", Fields: changedFields(old, node)})
		}
	}
	for _, node := range before.Nodes {
		if _, kept := previous[node.ID]; kept {
			changes = append(changes, model.ProxyChange{Target: "node:" + node.ID, Name: node.Name, Action: "remove", Fields: model.ProxyFieldPairs(nodeFields(node), false)})
		}
	}
	redactProxyChanges(changes)
	return changes
}

func nodeName(cfg model.ProxyConfig, id string) any {
	for _, node := range cfg.Nodes {
		if node.ID == id {
			return node.Name
		}
	}
	return nil
}

func scanEnabled(route *model.ProxyScanRoute) bool {
	return route != nil && route.Enabled
}

func scanIDs(route *model.ProxyScanRoute) []string {
	if route == nil {
		return nil
	}
	return route.NodeIDs
}

func scanNodeNames(cfg model.ProxyConfig) []string {
	names := []string{}
	for _, id := range scanIDs(cfg.ScanRoute) {
		name, _ := nodeName(cfg, id).(string)
		names = append(names, name)
	}
	return names
}

// nodeFields 返回可对外展示的节点字段；密码只以 "set" 表示已保存。
func nodeFields(n model.ProxyNode) map[string]any {
	var password any
	if len(n.Ciphertext) != 0 {
		password = "set"
	}
	return map[string]any{
		"name": n.Name, "protocol": n.Protocol, "host": n.Host, "port": n.Port, "username": n.Username,
		"enabled": n.Enabled, "remark": n.Remark, "password": password,
	}
}

func changedFields(old, new model.ProxyNode) map[string][]any {
	before, after := nodeFields(old), nodeFields(new)
	changes := map[string][]any{}
	for name, value := range after {
		if !reflect.DeepEqual(before[name], value) {
			changes[name] = []any{before[name], value}
		}
	}
	// 重新输入的密码与原密码同为 "set"，需要单独识别。
	if len(old.Ciphertext) != 0 && len(new.Ciphertext) != 0 && !bytes.Equal(old.Ciphertext, new.Ciphertext) {
		changes["password"] = []any{"set", "set"}
	}
	return changes
}
