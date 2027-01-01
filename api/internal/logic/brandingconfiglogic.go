package logic

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"io"
	"mime"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/core/logx"
)

const brandingConfigKey = "branding_config"

// 单张 Logo 上限：约 1MB base64（≈ 750KB 原图），避免异常大对象写入
const brandingLogoMaxBytes = 1 << 20

// Validate embedded images without fetching remote logo URLs. Keep legacy
// percent-encoded SVGs and the raster formats accepted by the uploader.
func validBrandingLogo(logo string) bool {
	if logo == "" {
		return true
	}
	if len(logo) > brandingLogoMaxBytes {
		return false
	}
	scheme, payload, _ := strings.Cut(logo, ":")
	if !strings.EqualFold(scheme, "data") {
		u, err := url.Parse(logo)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
			return false
		}
		decoded, err := url.PathUnescape(logo)
		return err == nil && publicSettingText(logo) && publicSettingText(decoded)
	}

	header, encoded, ok := strings.Cut(payload, ",")
	if !ok || encoded == "" || !publicSettingText(header) {
		return false
	}
	// data URL 的 ;base64 是独立的末尾标记，不是 MIME 参数值的一部分。
	last := strings.LastIndexByte(header, ';')
	isBase64 := last >= 0 && strings.EqualFold(header[last+1:], "base64")
	if isBase64 {
		header = header[:last]
	}
	if strings.EqualFold(header, "image/svg+xml;utf8") {
		header = "image/svg+xml;charset=UTF-8" // 兼容旧版的简写
	}
	kind, _, err := mime.ParseMediaType(header)
	if err != nil {
		return false
	}
	decoded, err := url.PathUnescape(encoded)
	if err != nil {
		return false
	}
	data := []byte(decoded)
	if isBase64 {
		data, err = base64.StdEncoding.DecodeString(decoded)
	}
	if err != nil || len(data) == 0 {
		return false
	}
	switch kind {
	case "image/svg+xml":
		return !model.PrivateSetting(string(data)) && validSVGImage(data)
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return validAvatarImage(data, "."+strings.TrimPrefix(kind, "image/"))
	default:
		return false
	}
}

func validSVGImage(data []byte) bool {
	decoder := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff"))))
	depth, root := 0, false
	for {
		offset := decoder.InputOffset()
		token, err := decoder.Token()
		if err == io.EOF {
			return root && depth == 0
		}
		if err != nil {
			return false
		}
		switch node := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				if root || node.Name.Local != "svg" || node.Name.Space != "http://www.w3.org/2000/svg" {
					return false
				}
				root = true
			}
			depth++
			switch strings.ToLower(node.Name.Local) {
			case "script", "foreignobject":
				return false
			}
			seen := make(map[xml.Name]bool, len(node.Attr))
			for _, attr := range node.Attr {
				if seen[attr.Name] || model.PrivateSetting(attr.Value) {
					return false
				}
				seen[attr.Name] = true
				name := strings.ToLower(attr.Name.Local)
				if strings.HasPrefix(name, "on") || (name == "href" && !strings.HasPrefix(strings.TrimSpace(attr.Value), "#")) {
					return false
				}
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			if (depth == 0 && len(bytes.TrimSpace(node)) != 0) || model.PrivateSetting(string(node)) {
				return false
			}
		case xml.Directive:
			return false
		case xml.ProcInst:
			if node.Target != "xml" || offset != 0 {
				return false
			}
		}
	}
}

// BrandingConfigGetLogic 获取品牌配置
type BrandingConfigGetLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewBrandingConfigGetLogic(ctx context.Context, svcCtx *svc.ServiceContext) *BrandingConfigGetLogic {
	return &BrandingConfigGetLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *BrandingConfigGetLogic) BrandingConfigGet() (*types.BrandingConfigResp, error) {
	setting, err := loadManagedSetting(l.ctx, l.svcCtx, brandingConfigKey)
	cfg := &setting.branding
	if err != nil || utf8.RuneCountInString(cfg.Title) > 32 || !publicSettingText(cfg.Title) ||
		!publicSettingText(cfg.UpdateTime) || !validBrandingLogo(cfg.LogoData) {
		return &types.BrandingConfigResp{Code: 500, Msg: "读取品牌配置失败"}, nil
	}
	return &types.BrandingConfigResp{Code: 0, Msg: "success", Config: cfg, Revision: setting.revision}, nil
}

// BrandingConfigSaveLogic 保存品牌配置
type BrandingConfigSaveLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewBrandingConfigSaveLogic(ctx context.Context, svcCtx *svc.ServiceContext) *BrandingConfigSaveLogic {
	return &BrandingConfigSaveLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *BrandingConfigSaveLogic) BrandingConfigSave(req *types.BrandingConfigSaveReq) (*types.BrandingConfigResp, error) {
	logoData := strings.TrimSpace(req.LogoData)
	title := strings.TrimSpace(req.Title)

	if logoData != "" {
		if len(logoData) > brandingLogoMaxBytes {
			return nil, xerr.NewParamError("Logo 大小超过 1MB 限制")
		}
		if !validBrandingLogo(logoData) {
			return nil, xerr.NewParamError("Logo 图片格式无效或尺寸过大")
		}
	}

	if utf8.RuneCountInString(title) > 32 {
		return nil, xerr.NewParamError("标题最多 32 个字符")
	}
	if !publicSettingText(req.Title) {
		return nil, xerr.NewParamError("品牌标题无效")
	}

	config := types.BrandingConfig{
		LogoData:   logoData,
		Title:      title,
		UpdateTime: time.Now().Format("2006-01-02 15:04:05"),
	}

	revision, code := saveManagedSetting(l.ctx, l.svcCtx, brandingConfigKey, req.Revision, config)
	if code == 409 {
		return &types.BrandingConfigResp{Code: 409, Msg: "品牌配置已变化，请重新加载"}, nil
	}
	if code != 0 {
		return &types.BrandingConfigResp{Code: code, Msg: "保存品牌配置失败"}, nil
	}
	return &types.BrandingConfigResp{
		Code:     0,
		Msg:      "保存成功",
		Revision: revision,
		Config:   &config,
	}, nil
}
