package logic

import (
	"context"
	"errors"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/logprivacy"
	"cscan/internal/model"
	"cscan/pkg/xerr"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/options"
)

// OpenApiLogic 开放 API 逻辑集合（只读，安全投影）。
// 路由层校验会话与菜单权限，使用 PAT 时还须满足只读授权范围。
// 每个 Logic 持有自己的 request ctx，并发安全。

const (
	openMaxPageSize = 100
	openDefPageSize = 20
)

func openPage(page, pageSize int) (int, int) {
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 {
		pageSize = openDefPageSize
	}
	if pageSize > openMaxPageSize {
		pageSize = openMaxPageSize
	}
	return page, pageSize
}

// Check normalized pages before multiplying. Out-of-range requests still
// return the requested page and the total for the same filter.
func openPageHasRows(page, size int, total int64) bool {
	return total > 0 && page-1 <= math.MaxInt/size && int64(page-1) <= (total-1)/int64(size)
}

func openDetailID(value, resource string) (string, error) {
	id := strings.TrimSpace(value)
	if id == "" {
		return "", xerr.NewParamError("缺少" + resource + " id")
	}
	if _, err := primitive.ObjectIDFromHex(id); err != nil {
		return "", xerr.NewParamError(resource + " id 无效")
	}
	return id, nil
}

// keywordFilter 构造大小写不敏感的模糊匹配 $or 子句。
func keywordFilter(fields []string, kw string) bson.M {
	if kw == "" {
		return nil
	}
	escaped := regexp.QuoteMeta(kw)
	or := make([]bson.M, 0, len(fields))
	for _, f := range fields {
		or = append(or, bson.M{f: bson.M{"$regex": escaped, "$options": "i"}})
	}
	return bson.M{"$or": or}
}

func mergeFilter(base bson.M, extra ...bson.M) bson.M {
	for _, e := range extra {
		for k, v := range e {
			if v != nil {
				base[k] = v
			}
		}
	}
	return base
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

// ---- 资产 ----

type OpenAssetsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOpenAssetsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OpenAssetsLogic {
	return &OpenAssetsLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *OpenAssetsLogic) Assets(req *types.OpenAssetsReq) (*types.OpenAssetsResp, error) {
	page, pageSize := openPage(req.Page, req.PageSize)
	filter := bson.M{}
	if kw := keywordFilter([]string{"authority", "host", "domain", "title", "server"}, req.Keyword); kw != nil {
		filter = mergeFilter(filter, kw)
	}
	if req.Category != "" {
		filter["category"] = req.Category
	}
	if req.RiskLevel != "" {
		filter["risk_level"] = req.RiskLevel
	}
	filter = constrainTokenRows(l.ctx, filter)
	m := model.NewAssetModel(l.svcCtx.MongoDB)
	total, err := m.Count(l.ctx, filter)
	if err != nil {
		return nil, err
	}
	var docs []model.Asset
	if openPageHasRows(page, pageSize, total) {
		docs, err = m.Find(l.ctx, filter, page, pageSize)
		if err != nil {
			return nil, err
		}
	}
	items := make([]*types.OpenAsset, 0, len(docs))
	for _, d := range docs {
		items = append(items, toOpenAsset(d))
	}
	return &types.OpenAssetsResp{
		Code: 0,
		Msg:  "ok",
		Data: &types.OpenListData{Items: items, Total: total, Page: page, PageSize: pageSize},
	}, nil
}

type OpenAssetDetailLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOpenAssetDetailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OpenAssetDetailLogic {
	return &OpenAssetDetailLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *OpenAssetDetailLogic) AssetDetail(req *types.OpenAssetDetailReq) (*types.OpenAssetDetailResp, error) {
	id, err := openDetailID(req.Id, "资产")
	if err != nil {
		return nil, err
	}
	m := model.NewAssetModel(l.svcCtx.MongoDB)
	doc, err := m.FindById(l.ctx, id)
	if err != nil {
		return nil, errors.New("资产查询失败")
	}
	if doc == nil || !tokenAllowsRow(l.ctx, doc.OrgId) {
		return nil, xerr.NewCodeError(xerr.AssetNotFound)
	}
	return &types.OpenAssetDetailResp{Code: 0, Msg: "ok", Data: toOpenAsset(*doc)}, nil
}

func openTextList(values []string) []string {
	out := slices.Clone(values)
	for i, value := range out {
		out[i] = logprivacy.Text(value)
	}
	return out
}

func toOpenAsset(d model.Asset) *types.OpenAsset {
	return &types.OpenAsset{
		Id:            d.Id.Hex(),
		Authority:     logprivacy.Text(d.Authority),
		Host:          logprivacy.Text(d.Host),
		Port:          d.Port,
		Category:      logprivacy.Text(d.Category),
		Domain:        logprivacy.Text(d.Domain),
		Service:       logprivacy.Text(d.Service),
		Server:        logprivacy.Text(d.Server),
		Title:         logprivacy.Text(d.Title),
		App:           openTextList(d.App),
		Fingerprints:  openTextList(d.Fingerprints),
		HttpStatus:    logprivacy.Text(d.HttpStatus),
		Labels:        openTextList(d.Labels),
		OrgId:         logprivacy.Text(d.OrgId),
		ColorTag:      logprivacy.Text(d.ColorTag),
		IsCDN:         d.IsCDN,
		CName:         logprivacy.Text(d.CName),
		IsCloud:       d.IsCloud,
		IsHTTP:        d.IsHTTP,
		TaskId:        logprivacy.Text(d.TaskId),
		Source:        logprivacy.Text(d.Source),
		RiskScore:     d.RiskScore,
		RiskLevel:     logprivacy.Text(d.RiskLevel),
		CreateTime:    fmtTime(d.CreateTime),
		UpdateTime:    fmtTime(d.UpdateTime),
		FirstSeenTime: fmtTime(d.FirstSeenTime),
	}
}

// ---- 漏洞 ----

type OpenVulnsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOpenVulnsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OpenVulnsLogic {
	return &OpenVulnsLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *OpenVulnsLogic) Vulns(req *types.OpenVulnsReq) (*types.OpenVulnsResp, error) {
	page, pageSize := openPage(req.Page, req.PageSize)
	filter := bson.M{}
	if kw := keywordFilter([]string{"url", "authority", "host", "vul_name"}, req.Keyword); kw != nil {
		filter = mergeFilter(filter, kw)
	}
	if req.Severity != "" {
		filter["severity"] = req.Severity
	}
	if req.Status != "" {
		filter["status"] = req.Status
	}
	m := model.NewVulModel(l.svcCtx.MongoDB)
	total, err := m.Count(l.ctx, filter)
	if err != nil {
		return nil, err
	}
	var docs []model.Vul
	if openPageHasRows(page, pageSize, total) {
		docs, err = m.Find(l.ctx, filter, page, pageSize)
		if err != nil {
			return nil, err
		}
	}
	items := make([]*types.OpenVul, 0, len(docs))
	for _, d := range docs {
		items = append(items, toOpenVul(d))
	}
	return &types.OpenVulnsResp{
		Code: 0,
		Msg:  "ok",
		Data: &types.OpenListData{Items: items, Total: total, Page: page, PageSize: pageSize},
	}, nil
}

type OpenVulnDetailLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOpenVulnDetailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OpenVulnDetailLogic {
	return &OpenVulnDetailLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *OpenVulnDetailLogic) VulnDetail(req *types.OpenVulnDetailReq) (*types.OpenVulnDetailResp, error) {
	id, err := openDetailID(req.Id, "漏洞")
	if err != nil {
		return nil, err
	}
	m := model.NewVulModel(l.svcCtx.MongoDB)
	doc, err := m.FindById(l.ctx, id)
	if err != nil {
		return nil, errors.New("漏洞查询失败")
	}
	if doc == nil {
		return nil, xerr.NewCodeError(xerr.VulNotFound)
	}
	return &types.OpenVulnDetailResp{Code: 0, Msg: "ok", Data: toOpenVul(*doc)}, nil
}

func toOpenVul(d model.Vul) *types.OpenVul {
	// 返回脱敏副本，避免改动原记录或共享的切片。
	refs := slices.Clone(d.References)
	for i, ref := range refs {
		refs[i] = logprivacy.URL(ref)
	}
	return &types.OpenVul{
		Id:            d.Id.Hex(),
		Authority:     logprivacy.Text(d.Authority),
		Host:          logprivacy.Text(d.Host),
		Port:          d.Port,
		Url:           logprivacy.URL(d.Url),
		Source:        logprivacy.Text(d.Source),
		Severity:      logprivacy.Text(d.Severity),
		VulName:       logprivacy.Text(d.VulName),
		Tags:          openTextList(d.Tags),
		CvssScore:     d.CvssScore,
		CveId:         logprivacy.Text(d.CveId),
		CweId:         logprivacy.Text(d.CweId),
		Remediation:   logprivacy.Text(d.Remediation),
		References:    refs,
		Status:        logprivacy.Text(d.Status),
		RiskSource:    logprivacy.Text(d.RiskSource),
		CreateTime:    fmtTime(d.CreateTime),
		UpdateTime:    fmtTime(d.UpdateTime),
		FirstSeenTime: fmtTime(d.FirstSeenTime),
		LastSeenTime:  fmtTime(d.LastSeenTime),
	}
}

// ---- 证书 ----

type OpenCertsLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOpenCertsLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OpenCertsLogic {
	return &OpenCertsLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *OpenCertsLogic) Certs(req *types.OpenCertsReq) (*types.OpenCertsResp, error) {
	page, pageSize := openPage(req.Page, req.PageSize)
	filter := bson.M{}
	if kw := keywordFilter([]string{"subject_dn", "issuer_dn", "authority", "host", "sans"}, req.Keyword); kw != nil {
		filter = mergeFilter(filter, kw)
	}
	m := model.NewCertModel(l.svcCtx.MongoDB)
	total, err := m.Count(l.ctx, filter)
	if err != nil {
		return nil, err
	}
	var docs []*model.Cert
	if openPageHasRows(page, pageSize, total) {
		opt := options.Find().
			SetSkip(int64(page-1) * int64(pageSize)).
			SetLimit(int64(pageSize)).
			SetSort(bson.D{{Key: "not_after", Value: 1}, {Key: "_id", Value: 1}})
		docs, err = m.Find(l.ctx, filter, opt)
		if err != nil {
			return nil, err
		}
	}
	items := make([]*types.OpenCert, 0, len(docs))
	for _, d := range docs {
		items = append(items, toOpenCert(d))
	}
	return &types.OpenCertsResp{
		Code: 0,
		Msg:  "ok",
		Data: &types.OpenListData{Items: items, Total: total, Page: page, PageSize: pageSize},
	}, nil
}

type OpenCertDetailLogic struct {
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewOpenCertDetailLogic(ctx context.Context, svcCtx *svc.ServiceContext) *OpenCertDetailLogic {
	return &OpenCertDetailLogic{ctx: ctx, svcCtx: svcCtx}
}

func (l *OpenCertDetailLogic) CertDetail(req *types.OpenCertDetailReq) (*types.OpenCertDetailResp, error) {
	id, err := openDetailID(req.Id, "证书")
	if err != nil {
		return nil, err
	}
	m := model.NewCertModel(l.svcCtx.MongoDB)
	doc, err := m.FindByID(l.ctx, id)
	if err != nil {
		return nil, errors.New("证书查询失败")
	}
	if doc == nil {
		return nil, xerr.NewCodeError(xerr.CertNotFound)
	}
	return &types.OpenCertDetailResp{Code: 0, Msg: "ok", Data: toOpenCert(doc)}, nil
}

func openCertName(name model.CertNameInfo) types.CertNameInfo {
	return types.CertNameInfo{
		Country:      logprivacy.Text(name.Country),
		Province:     logprivacy.Text(name.Province),
		Locality:     logprivacy.Text(name.Locality),
		Organization: logprivacy.Text(name.Organization),
		OrgUnit:      logprivacy.Text(name.OrgUnit),
		CommonName:   logprivacy.Text(name.CommonName),
		Email:        logprivacy.Text(name.Email),
	}
}

func toOpenCert(d *model.Cert) *types.OpenCert {
	if d == nil {
		return nil
	}
	fingerprints := maps.Clone(d.Fingerprints)
	for key, value := range fingerprints {
		if logprivacy.SensitiveField(key) || logprivacy.IsSensitive(key) {
			delete(fingerprints, key)
			continue
		}
		fingerprints[key] = logprivacy.Text(value)
	}
	return &types.OpenCert{
		Id:           d.Id.Hex(),
		Host:         logprivacy.Text(d.Host),
		Port:         d.Port,
		Authority:    logprivacy.Text(d.Authority),
		Subject:      openCertName(d.Subject),
		SubjectDN:    logprivacy.Text(d.SubjectDN),
		Issuer:       openCertName(d.Issuer),
		IssuerDN:     logprivacy.Text(d.IssuerDN),
		SerialNumber: logprivacy.Text(d.SerialNumber),
		SigAlg:       logprivacy.Text(d.SigAlg),
		NotBefore:    fmtTime(d.NotBefore),
		NotAfter:     fmtTime(d.NotAfter),
		Version:      d.Version,
		SANs:         openTextList(d.SANs),
		Fingerprints: fingerprints,
		IsSelfSigned: d.IsSelfSigned,
		CreateTime:   fmtTime(d.CreateTime),
	}
}
