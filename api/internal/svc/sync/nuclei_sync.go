package sync

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"cscan/internal/model"
	"cscan/pkg/template"

	"github.com/zeromicro/go-zero/core/logx"
	"gopkg.in/yaml.v3"
)

// NucleiSyncService Nuclei模板同步服务
type NucleiSyncService struct {
	model      *model.NucleiTemplateModel
	categories []string
	stats      map[string]int
}

// NewNucleiSyncService 创建同步服务
func NewNucleiSyncService(model *model.NucleiTemplateModel) *NucleiSyncService {
	return &NucleiSyncService{
		model:      model,
		categories: []string{},
		stats:      map[string]int{},
	}
}

func (s *NucleiSyncService) syncTemplates(ctx context.Context, seedOnly bool) {
	templatesDir := getNucleiTemplatesDir()
	if templatesDir == "" {
		logx.Info("[NucleiSync] Nuclei templates directory not found, skipping sync")
		return
	}

	logx.Infof("[NucleiSync] Starting sync from: %s", templatesDir)
	startTime := time.Now()

	var templates []*model.NucleiTemplate
	batchSize := 500
	totalCount := 0
	flush := func() error {
		if len(templates) == 0 {
			return nil
		}
		if seedOnly {
			inserted, err := s.model.SeedBuiltins(ctx, templates)
			if err != nil {
				return err
			}
			totalCount += inserted
		} else {
			if err := s.model.BulkUpsert(ctx, templates); err != nil {
				return err
			}
			totalCount += len(templates)
		}
		templates = templates[:0]
		return nil
	}

	err := filepath.Walk(templatesDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		if !strings.HasSuffix(path, ".yaml") && !strings.HasSuffix(path, ".yml") {
			return nil
		}

		template := parseNucleiTemplateFile(path, templatesDir)
		if template == nil {
			return nil
		}

		templates = append(templates, template)

		if len(templates) >= batchSize {
			return flush()
		}

		return nil
	})

	if err == nil {
		err = flush()
	}
	if err != nil {
		logx.Errorf("[NucleiSync] Sync failed after %d confirmed writes: %v", totalCount, err)
	} else {
		logx.Infof("[NucleiSync] Completed: %d templates written in %v", totalCount, time.Since(startTime))
	}

	s.RefreshCache(ctx)
}

// RefreshCache 刷新缓存
func (s *NucleiSyncService) RefreshCache(ctx context.Context) {
	categories, err := s.model.GetCategories(ctx)
	if err == nil {
		sort.Strings(categories)
		s.categories = categories
	}

	stats, err := s.model.GetStats(ctx)
	if err == nil {
		s.stats = stats
	}

	logx.Infof("[NucleiCache] Refreshed: %d categories", len(s.categories))
}

// GetCategories 获取分类
func (s *NucleiSyncService) GetCategories() []string {
	return s.categories
}

// GetStats 获取统计
func (s *NucleiSyncService) GetStats() map[string]int {
	return s.stats
}

// getNucleiTemplatesDir 获取Nuclei模板目录
// 优先级：用户目录 > Docker内置兜底目录
func getNucleiTemplatesDir() string {
	homeDir, _ := os.UserHomeDir()
	possiblePaths := []string{
		// Nuclei 内置更新功能的默认目录（优先）
		filepath.Join(homeDir, "nuclei-templates"),
		// 其他可能的位置
		filepath.Join(homeDir, ".local", "nuclei-templates"),
		filepath.Join(homeDir, ".nuclei-templates"),
		"/opt/nuclei-templates",
		"/app/data/nuclei-templates",
		// Docker 构建时预下载的兜底模板（最后使用）
		"/app/nuclei-templates-builtin",
		"C:\\nuclei-templates",
	}

	for _, path := range possiblePaths {
		if info, err := os.Stat(path); err == nil && info.IsDir() {
			// 检查目录是否有内容
			if entries, err := os.ReadDir(path); err == nil && len(entries) > 0 {
				return path
			}
		}
	}
	return ""
}

// NucleiTemplateYAML 用于解析YAML的结构
type NucleiTemplateYAML struct {
	Id   string `yaml:"id"`
	Info struct {
		Name        string `yaml:"name"`
		Author      any    `yaml:"author"`
		Severity    string `yaml:"severity"`
		Description string `yaml:"description"`
		Tags        string `yaml:"tags"`
	} `yaml:"info"`
}

// parseNucleiTemplateFile 解析Nuclei模板文件
func parseNucleiTemplateFile(filePath, baseDir string) *model.NucleiTemplate {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil
	}

	var info NucleiTemplateYAML
	if err := yaml.Unmarshal(data, &info); err != nil {
		return nil
	}

	if info.Id == "" {
		return nil
	}

	relPath, _ := filepath.Rel(baseDir, filePath)
	category := ""
	if parts := strings.Split(relPath, string(os.PathSeparator)); len(parts) > 1 {
		category = parts[0]
	}

	author := ""
	switch v := info.Info.Author.(type) {
	case string:
		author = v
	case []interface{}:
		var authors []string
		for _, a := range v {
			if s, ok := a.(string); ok {
				authors = append(authors, s)
			}
		}
		author = strings.Join(authors, ", ")
	}

	var tags []string
	if info.Info.Tags != "" {
		for _, tag := range strings.Split(info.Info.Tags, ",") {
			tag = strings.TrimSpace(tag)
			if tag != "" {
				tags = append(tags, tag)
			}
		}
	}

	severity := template.NormalizeSeverity(info.Info.Severity)

	// Parse additional metadata using template parser
	content := string(data)
	templateInfo, parseErr := template.ParseTemplateInfo(content)

	// Initialize new fields with default values
	var cvssScore float64
	var cvssMetrics string
	var cveIds []string
	var cweIds []string
	var references []string
	var remediation string
	var vendor, product string

	// Extract metadata if parsing succeeded
	if parseErr == nil && templateInfo != nil {
		cvssScore = templateInfo.GetCvssScore()
		cvssMetrics = templateInfo.GetCvssMetrics()
		cveIds = templateInfo.GetCveIds()
		cweIds = templateInfo.GetCweIds()
		references = templateInfo.GetReferences()
		remediation = templateInfo.GetRemediation()
		vendor = templateInfo.GetVendor()
		product = templateInfo.GetProduct()
	}

	// 请求协议：从模板顶层协议键解析，失败时回退用顶级目录
	protocol := template.ParseProtocol(content)
	if protocol == "" {
		protocol = category
	}
	// 高风险类别默认停用，由管理员按需显式启用
	disabledReason := template.UnsafeClass(protocol, tags)

	return &model.NucleiTemplate{
		TemplateId:  info.Id,
		Name:        info.Info.Name,
		Author:      author,
		Severity:    severity,
		Description: info.Info.Description,
		Tags:        tags,
		Category:    category,
		Protocol:    protocol,
		Vendor:      vendor,
		Product:     product,
		FilePath:    relPath,
		Content:     content,
		Enabled:     disabledReason == "",
		// New fields - vulnerability knowledge base
		CvssScore:      cvssScore,
		CvssMetrics:    cvssMetrics,
		CveIds:         cveIds,
		CweIds:         cweIds,
		References:     references,
		Remediation:    remediation,
		DisabledReason: disabledReason,
	}
}
