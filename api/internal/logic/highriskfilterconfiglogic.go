package logic

import (
	"context"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"

	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
)

const highRiskFilterConfigKey = "high_risk_filter_config"

func publicNotifyLabels(groups ...[]string) bool {
	for _, group := range groups {
		for _, label := range group {
			if !publicNotifyText(label) {
				return false
			}
		}
	}
	return true
}

// HighRiskFilterConfigGetLogic 获取高危过滤配置
type HighRiskFilterConfigGetLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewHighRiskFilterConfigGetLogic(ctx context.Context, svcCtx *svc.ServiceContext) *HighRiskFilterConfigGetLogic {
	return &HighRiskFilterConfigGetLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

// Validate BSON before decoding. The driver otherwise accepts numeric
// switches, binary labels and null list elements as ordinary values.
func validStoredNotification(fields map[string]bson.RawValue) bool {
	if fields["enabled"].Type != bson.TypeBoolean {
		return false
	}
	for _, name := range []string{"new_asset_notify", "new_risk_notify", "fixed_notify"} {
		kind := fields[name].Type
		if kind != 0 && kind != bson.TypeBoolean && !(kind == bson.TypeNull && name != "new_asset_notify") {
			return false
		}
	}
	if updated := fields["update_time"]; updated.Type != 0 &&
		(updated.Type != bson.TypeString || !publicNotifyText(updated.StringValue())) {
		return false
	}
	for _, name := range []string{"high_risk_ports", "high_risk_fingerprints", "high_risk_poc_severities"} {
		v := fields[name]
		if v.Type == 0 || v.Type == bson.TypeNull {
			continue
		}
		array, ok := v.ArrayOK()
		if !ok {
			return false
		}
		items, err := array.Values()
		if err != nil {
			return false
		}
		seen := make(map[int64]bool)
		for _, item := range items {
			if name != "high_risk_ports" {
				if item.Type != bson.TypeString || !publicNotifyText(item.StringValue()) {
					return false
				}
				continue
			}
			if item.Type != bson.TypeInt32 && item.Type != bson.TypeInt64 {
				return false
			}
			port := item.AsInt64()
			if port < 1 || port > 65535 || seen[port] {
				return false
			}
			seen[port] = true
		}
	}
	return true
}

func (l *HighRiskFilterConfigGetLogic) HighRiskFilterConfigGet() (*types.HighRiskFilterConfigResp, error) {
	current, err := loadManagedSetting(l.ctx, l.svcCtx, highRiskFilterConfigKey)
	if err != nil {
		return &types.HighRiskFilterConfigResp{Code: 500, Msg: "读取通知过滤配置失败"}, nil
	}
	if current.revision == settingAbsent {
		current.notification = types.HighRiskFilterConfig{
			HighRiskFingerprints: []string{}, HighRiskPorts: []int{}, HighRiskPocSeverities: []string{},
		}
	}
	return &types.HighRiskFilterConfigResp{Code: 0, Msg: "success", Revision: current.revision, Config: &current.notification}, nil
}

// HighRiskFilterConfigSaveLogic 保存高危过滤配置
type HighRiskFilterConfigSaveLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewHighRiskFilterConfigSaveLogic(ctx context.Context, svcCtx *svc.ServiceContext) *HighRiskFilterConfigSaveLogic {
	return &HighRiskFilterConfigSaveLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *HighRiskFilterConfigSaveLogic) HighRiskFilterConfigSave(req *types.HighRiskFilterConfigSaveReq) (*types.HighRiskFilterConfigResp, error) {
	if !publicNotifyLabels(req.HighRiskFingerprints, req.HighRiskPocSeverities) {
		return &types.HighRiskFilterConfigResp{Code: 400, Msg: "过滤条件不能包含凭据、控制字符或脱敏占位符"}, nil
	}
	seen := make(map[int]bool)
	for _, port := range req.HighRiskPorts {
		if port < 1 || port > 65535 || seen[port] {
			return &types.HighRiskFilterConfigResp{Code: 400, Msg: "端口应在 1 至 65535 之间且不能重复"}, nil
		}
		seen[port] = true
	}
	config := types.HighRiskFilterConfig{
		Enabled:               req.Enabled,
		HighRiskFingerprints:  req.HighRiskFingerprints,
		HighRiskPorts:         convertPortsToIntSlice(req.HighRiskPorts),
		HighRiskPocSeverities: convertSeveritiesToEnglish(req.HighRiskPocSeverities),
		NewAssetNotify:        req.NewAssetNotify,
		NewRiskNotify:         req.NewRiskNotify,
		FixedNotify:           req.FixedNotify,
		UpdateTime:            time.Now().Format("2006-01-02 15:04:05"),
	}

	// 确保数组不为nil
	if config.HighRiskFingerprints == nil {
		config.HighRiskFingerprints = []string{}
	}
	if config.HighRiskPorts == nil {
		config.HighRiskPorts = []int{}
	}
	if config.HighRiskPocSeverities == nil {
		config.HighRiskPocSeverities = []string{}
	}

	revision, code := saveManagedSetting(l.ctx, l.svcCtx, highRiskFilterConfigKey, req.Revision, config)
	if code == 409 {
		return &types.HighRiskFilterConfigResp{Code: 409, Msg: "通知过滤配置已变更，请刷新后重试"}, nil
	}
	if code != 0 {
		return &types.HighRiskFilterConfigResp{
			Code: 500,
			Msg:  "保存通知过滤配置失败",
		}, nil
	}

	return &types.HighRiskFilterConfigResp{
		Code:     0,
		Msg:      "保存成功",
		Revision: revision,
		Config:   &config,
	}, nil
}
