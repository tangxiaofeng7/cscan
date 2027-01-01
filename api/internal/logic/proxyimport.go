package logic

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"cscan/api/internal/svc"
	"cscan/internal/model"
)

const ProxyConfigMaxBytes = 1 << 20

var ErrProxyPoolTooLarge = errors.New("proxy pool exceeds the editable configuration size")

type ProxyImportRequest struct {
	Revision *int64 `json:"revision"`
	Content  string `json:"content"`
}

type ProxyImportResult struct {
	model.ProxyImportSummary
	Config ProxyConfigSnapshot `json:"config"`
}

// ImportProxies 批量导入与手动编辑共用版本检查、凭据加密和原子审计记录。
func ImportProxies(ctx context.Context, s *svc.ServiceContext, req ProxyImportRequest, actor ProxyActor) (ProxyImportResult, error) {
	var result ProxyImportResult
	if req.Revision == nil || *req.Revision < 0 || strings.TrimSpace(req.Content) == "" {
		return result, ErrProxyInvalid
	}
	db := s.MongoDB
	current, err := model.LoadProxyConfig(ctx, db)
	if err != nil {
		return result, err
	}
	actor = actor.clean()
	if *req.Revision != current.Revision {
		auditProxyRejection(ctx, db, actor, *req.Revision, ErrProxyConflict)
		return result, ErrProxyConflict
	}
	next := current
	passwords := model.NewProxyPasswords(s.Config.Redis.Pass)
	next.Nodes, result.ProxyImportSummary, err = passwords.ImportProxyLines(current.Nodes, req.Content)
	if err != nil {
		return ProxyImportResult{}, err
	}
	if result.Imported == 0 && result.Updated == 0 {
		if result.Invalid > 0 {
			auditProxyRejection(ctx, db, actor, current.Revision, ErrProxyInvalid)
		}
		result.Config = proxySnapshot(current)
		return result, nil
	}
	// 地址列表远小于展开后的节点。保存接口要求提交完整配置，导入不能使后续编辑超出请求限制。
	// 快照中的 hasPassword 字段为后续编辑预留空间。
	if result.Imported > 0 {
		data, err := json.Marshal(proxySnapshot(next))
		if err != nil {
			return ProxyImportResult{}, err
		}
		if len(data) > ProxyConfigMaxBytes {
			auditProxyRejection(ctx, db, actor, current.Revision, ErrProxyInvalid)
			return ProxyImportResult{}, ErrProxyPoolTooLarge
		}
	}
	result.Config, err = commitProxyConfig(ctx, db, current, next, actor)
	if err != nil {
		auditProxyRejection(ctx, db, actor, current.Revision, err)
		return ProxyImportResult{}, err
	}
	return result, nil
}
