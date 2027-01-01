package logic

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"unicode"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/logprivacy"
	"cscan/internal/model"
	"cscan/pkg/xerr"
)

type SubfinderLogic struct {
	ctx context.Context
	svc *svc.ServiceContext
}

func NewSubfinderLogic(ctx context.Context, svc *svc.ServiceContext) *SubfinderLogic {
	return &SubfinderLogic{ctx: ctx, svc: svc}
}

// ProviderList 获取所有Subfinder数据源配置
func (l *SubfinderLogic) ProviderList() (*types.SubfinderProviderListResp, error) {
	providerModel := model.NewSubfinderProviderModel(l.svc.MongoDB)
	docs, err := providerModel.FindAll(l.ctx)
	if err != nil {
		return &types.SubfinderProviderListResp{Code: xerr.ServerError, Msg: "查询失败"}, nil
	}

	list := make([]types.SubfinderProvider, 0, len(docs))
	for _, doc := range docs {
		// 对密钥进行脱敏处理
		maskedKeys := make([]string, len(doc.Keys))
		for i := range maskedKeys {
			maskedKeys[i] = "****"
		}
		description := logprivacy.Text(doc.Description)
		if doc.DescriptionPrivate || doc.ContainsKey(doc.Description) {
			description = logprivacy.Omitted
		}
		list = append(list, types.SubfinderProvider{
			Id:          doc.Id.Hex(),
			Revision:    doc.EditRevision(),
			Provider:    logprivacy.Text(doc.Provider),
			Keys:        maskedKeys,
			Status:      logprivacy.Text(doc.Status),
			Description: description,
			CreateTime:  doc.CreateTime.Local().Format("2006-01-02 15:04:05"),
			UpdateTime:  doc.UpdateTime.Local().Format("2006-01-02 15:04:05"),
		})
	}

	return &types.SubfinderProviderListResp{Code: 0, Msg: "success", List: list}, nil
}

var providerName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func validProviderKeys(keys []string) bool {
	for _, key := range keys {
		if key == "" || strings.TrimSpace(key) != key || strings.Contains(key, "****") ||
			strings.IndexFunc(key, unicode.IsControl) >= 0 || strings.ContainsRune(key, unicode.ReplacementChar) {
			return false
		}
	}
	return len(keys) != 0
}

func providerSaveError(err error) *types.APIConfigSaveResp {
	if errors.Is(err, model.ErrProviderConflict) {
		return &types.APIConfigSaveResp{Code: http.StatusConflict, Msg: "配置已变化，请刷新后重试"}
	}
	return &types.APIConfigSaveResp{Code: xerr.ServerError, Msg: "保存失败"}
}

func (l *SubfinderLogic) ProviderSave(req *types.SubfinderProviderSaveReq) (*types.APIConfigSaveResp, error) {
	if !providerName.MatchString(req.Provider) || (req.Status != model.StatusEnable && req.Status != model.StatusDisable) ||
		(len(req.Keys) > 0 && !validProviderKeys(req.Keys)) ||
		(req.Description != nil && (*req.Description == logprivacy.Omitted || logprivacy.IsSensitive(*req.Description))) {
		return &types.APIConfigSaveResp{Code: xerr.ParamError, Msg: "数据源配置无效"}, nil
	}
	store := model.NewSubfinderProviderModel(l.svc.MongoDB)
	current, err := store.FindByProvider(l.ctx, req.Provider)
	if err != nil {
		return providerSaveError(err), nil
	}
	if req.Revision != current.EditRevision() {
		return providerSaveError(model.ErrProviderConflict), nil
	}
	if len(req.Keys) == 0 && (current == nil || (req.Status == model.StatusEnable && !validProviderKeys(current.Keys))) {
		return &types.APIConfigSaveResp{Code: xerr.ParamError, Msg: "请输入有效密钥"}, nil
	}
	change := model.SubfinderProvider{Provider: req.Provider, Keys: req.Keys, Status: req.Status}
	if req.Description != nil && (current.ContainsKey(*req.Description) || change.ContainsKey(*req.Description)) {
		return &types.APIConfigSaveResp{Code: xerr.ParamError, Msg: "数据源配置无效"}, nil
	}
	saved, err := store.SaveIfCurrent(l.ctx, current, change, req.Description)
	if err != nil {
		return providerSaveError(err), nil
	}
	return &types.APIConfigSaveResp{Msg: "保存成功", Revision: saved.EditRevision()}, nil
}

// ProviderInfo 获取所有支持的数据源信息
func (l *SubfinderLogic) ProviderInfo() (*types.SubfinderProviderInfoResp, error) {
	// 从model中获取预定义的数据源信息
	list := make([]types.SubfinderProviderMeta, 0, len(model.SubfinderProviderInfo))
	for _, info := range model.SubfinderProviderInfo {
		list = append(list, types.SubfinderProviderMeta{
			Provider:    info.Provider,
			Name:        info.Name,
			Description: info.Description,
			KeyFormat:   info.KeyFormat,
			URL:         info.URL,
		})
	}

	return &types.SubfinderProviderInfoResp{Code: 0, Msg: "success", List: list}, nil
}
