package onlineapi

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// FofaVersion Fofa API版本
type FofaVersion string

const (
	FofaVersionDefault FofaVersion = "v1" // fofa.info (默认版本)
	FofaVersionV5      FofaVersion = "v5" // v5.fofa.info
)

// FofaClient Fofa API客户端
type FofaClient struct {
	key     string
	version FofaVersion
	client  *http.Client
}

// NewFofaClient 创建Fofa客户端（默认fofa.info版本）
func NewFofaClient(key, version string) *FofaClient {
	v := FofaVersionDefault
	if version == "v5" {
		v = FofaVersionV5
	}
	return &FofaClient{
		key:     key,
		version: v,
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// getBaseURL 根据版本返回API基础URL
func (c *FofaClient) getBaseURL() string {
	if c.version == FofaVersionV5 {
		return "https://v5.fofa.info"
	}
	return "https://fofa.info"
}

// FofaResult Fofa查询结果
type FofaResult struct {
	Error   bool       `json:"error"`
	ErrMsg  string     `json:"errmsg"`
	Mode    string     `json:"mode"`
	Page    int        `json:"page"`
	Query   string     `json:"query"`
	Size    int        `json:"size"`
	Results [][]string `json:"results"`
}

// FofaAsset Fofa资产
type FofaAsset struct {
	Host     string `json:"host"`
	IP       string `json:"ip"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	Domain   string `json:"domain"`
	Title    string `json:"title"`
	Server   string `json:"server"`
	Country  string `json:"country"`
	City     string `json:"city"`
	ASN      string `json:"asn"`
	Banner   string `json:"banner"`
	Cert     string `json:"cert"`
	ICP      string `json:"icp"`
	Product  string `json:"product"`
	OS       string `json:"os"`
}

// Search 搜索
func (c *FofaClient) Search(ctx context.Context, query string, page, size int) (*FofaResult, error) {
	if c.key == "" {
		return nil, fmt.Errorf("fofa key is empty")
	}

	// Base64编码查询语句
	queryBase64 := base64.StdEncoding.EncodeToString([]byte(query))

	// 构建URL（新版API只需要key，不需要email）
	apiURL := fmt.Sprintf(
		"%s/api/v1/search/all?key=%s&qbase64=%s&page=%d&size=%d&fields=host,ip,port,protocol,domain,title,server,country,city,as_number,banner,cert,icp,product,os",
		c.getBaseURL(),
		url.QueryEscape(c.key),
		url.QueryEscape(queryBase64),
		page,
		size,
	)

	req, err := http.NewRequestWithContext(ctx, "GET", apiURL, nil)
	if err != nil {
		return nil, fmt.Errorf("FOFA 请求构造失败")
	}

	var result FofaResult
	if err := readProviderJSON(c.client, req, &result); err != nil {
		return nil, err
	}

	if result.Error {
		if strings.HasPrefix(result.ErrMsg, "[820031]") {
			return nil, fmt.Errorf("FOFA 配额不足")
		}
		if strings.Contains(result.ErrMsg, "45012") {
			return nil, fmt.Errorf("FOFA 请求过于频繁 (45012)")
		}
		return nil, fmt.Errorf("FOFA 拒绝请求")
	}

	return &result, nil
}

// ParseResults 解析结果
func (c *FofaClient) ParseResults(result *FofaResult) []FofaAsset {
	var assets []FofaAsset

	for _, row := range result.Results {
		if len(row) < 15 {
			continue
		}

		port, _ := strconv.Atoi(row[2])
		asset := FofaAsset{
			Host:     row[0],
			IP:       row[1],
			Port:     port,
			Protocol: row[3],
			Domain:   row[4],
			Title:    row[5],
			Server:   row[6],
			Country:  row[7],
			City:     row[8],
			ASN:      row[9],
			Banner:   row[10],
			Cert:     row[11],
			ICP:      row[12],
			Product:  row[13],
			OS:       row[14],
		}
		assets = append(assets, asset)
	}

	return assets
}

// SearchByIP 按IP搜索
func (c *FofaClient) SearchByIP(ctx context.Context, ip string, page, size int) ([]FofaAsset, error) {
	query := fmt.Sprintf(`ip="%s"`, ip)
	result, err := c.Search(ctx, query, page, size)
	if err != nil {
		return nil, err
	}
	return c.ParseResults(result), nil
}

// SearchByDomain 按域名搜索
func (c *FofaClient) SearchByDomain(ctx context.Context, domain string, page, size int) ([]FofaAsset, error) {
	query := fmt.Sprintf(`domain="%s"`, domain)
	result, err := c.Search(ctx, query, page, size)
	if err != nil {
		return nil, err
	}
	return c.ParseResults(result), nil
}

// SearchByTitle 按标题搜索
func (c *FofaClient) SearchByTitle(ctx context.Context, title string, page, size int) ([]FofaAsset, error) {
	query := fmt.Sprintf(`title="%s"`, title)
	result, err := c.Search(ctx, query, page, size)
	if err != nil {
		return nil, err
	}
	return c.ParseResults(result), nil
}

// SearchByOrg 按组织搜索
func (c *FofaClient) SearchByOrg(ctx context.Context, org string, page, size int) ([]FofaAsset, error) {
	query := fmt.Sprintf(`org="%s"`, org)
	result, err := c.Search(ctx, query, page, size)
	if err != nil {
		return nil, err
	}
	return c.ParseResults(result), nil
}

// SearchByICPBeian 按ICP备案搜索
func (c *FofaClient) SearchByICPBeian(ctx context.Context, icp string, page, size int) ([]FofaAsset, error) {
	query := fmt.Sprintf(`icp="%s"`, icp)
	result, err := c.Search(ctx, query, page, size)
	if err != nil {
		return nil, err
	}
	return c.ParseResults(result), nil
}

// BuildQuery 构建查询语句
func BuildFofaQuery(conditions map[string]string) string {
	var parts []string
	for key, value := range conditions {
		if value != "" {
			parts = append(parts, fmt.Sprintf(`%s="%s"`, key, value))
		}
	}
	return strings.Join(parts, " && ")
}
