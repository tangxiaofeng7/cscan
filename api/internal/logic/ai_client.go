package logic

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"cscan/internal/model"
	"cscan/pkg/httpclient"

	"github.com/zeromicro/go-zero/core/logx"
)

// ai429MaxRetry 429 限流最大重试次数
const ai429MaxRetry = 2

// ai429BaseDelay 429 限流重试基础延迟（实际延迟 = baseDelay * attempt）
const ai429BaseDelay = 5 * time.Second

var (
	// aiClient AI 调用专用连接池客户端（无客户端级超时，由调用方 context 控制）
	aiClient     *http.Client
	aiClientOnce sync.Once
)

// aiHTTPClient 返回 AI 调用专用客户端。
// 默认客户端带 30s 硬超时，会截断慢速 AI 接口的响应；此处不设客户端级超时，
// 请求生命周期完全由调用方 context 控制。
func aiHTTPClient() *http.Client {
	aiClientOnce.Do(func() {
		cfg := httpclient.DefaultPoolConfig()
		cfg.Timeout = 0
		aiClient = httpclient.NewPooledClient(cfg)
	})
	return aiClient
}

// AIClient 大模型调用客户端（OpenAI/Anthropic兼容）
type AIClient struct {
	protocol string // openai / anthropic
	baseUrl  string
	apiKey   string
	model    string
}

// NewAIClientFromConfig 从已有的AI配置构造客户端
// 配置来源于系统管理→AI配置页面存储的APIConfig（platform="ai"）
func NewAIClientFromConfig(cfg *model.APIConfig) *AIClient {
	// Key 字段存储格式: protocol|baseUrl|model
	parts := strings.Split(cfg.Key, "|")
	protocol, baseUrl, modelName := "openai", "", ""
	if len(parts) >= 3 {
		protocol = parts[0]
		baseUrl = parts[1]
		modelName = parts[2]
	}
	return &AIClient{
		protocol: protocol,
		baseUrl:  baseUrl,
		apiKey:   cfg.Secret,
		model:    modelName,
	}
}

// chatMessage 通用消息结构
type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// openAIRequest OpenAI协议请求体
type openAIRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	MaxTokens   int           `json:"max_tokens"`
	Temperature float64       `json:"temperature,omitempty"`
}

// openAIResponse OpenAI协议响应体
type openAIResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// anthropicRequest Anthropic协议请求体
type anthropicRequest struct {
	Model     string        `json:"model"`
	Messages  []chatMessage `json:"messages"`
	MaxTokens int           `json:"max_tokens"`
}

// anthropicResponse Anthropic协议响应体
type anthropicResponse struct {
	Content []struct {
		Text string `json:"text"`
		Type string `json:"type"`
	} `json:"content"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// Chat 调用大模型，返回文本内容
func (c *AIClient) Chat(ctx context.Context, prompt string, maxTokens int) (string, error) {
	if c.baseUrl == "" {
		return "", fmt.Errorf("AI服务地址未配置")
	}
	if c.apiKey == "" {
		return "", fmt.Errorf("AI API密钥未配置")
	}

	client := aiHTTPClient()

	var url string
	var reqBody interface{}
	var headers = map[string]string{
		"Content-Type": "application/json",
	}

	base := strings.TrimRight(c.baseUrl, "/")

	if c.protocol == "anthropic" {
		// Anthropic协议
		url = base + "/v1/messages"
		headers["x-api-key"] = c.apiKey
		headers["anthropic-version"] = "2023-06-01"
		reqBody = anthropicRequest{
			Model:     c.model,
			Messages:  []chatMessage{{Role: "user", Content: prompt}},
			MaxTokens: maxTokens,
		}
	} else {
		// OpenAI兼容协议：baseUrl可能已包含/v1后缀，避免重复拼接
		suffix := "/chat/completions"
		matched, _ := regexp.MatchString(`(?i)/v1$`, base)
		if !matched {
			suffix = "/v1/chat/completions"
		}
		url = base + suffix
		headers["Authorization"] = "Bearer " + c.apiKey
		reqBody = openAIRequest{
			Model:       c.model,
			Messages:    []chatMessage{{Role: "user", Content: prompt}},
			MaxTokens:   maxTokens,
			Temperature: 0.1,
		}
	}

	bodyBytes, err := json.Marshal(reqBody)
	if err != nil {
		return "", errors.New("序列化请求失败")
	}

	// 429 限流重试：AI 服务返回 429 时按递增延迟重试
	for attempt := 0; ; attempt++ {
		result, retryable, err := c.doChatRequest(ctx, client, url, headers, bodyBytes)
		if err == nil {
			return result, nil
		}
		if !retryable || attempt >= ai429MaxRetry {
			return "", err
		}
		delay := ai429BaseDelay * time.Duration(attempt+1)
		logx.Infof("[AIClient] 429 rate limited, retry %d/%d after %v", attempt+1, ai429MaxRetry, delay)
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(delay):
		}
	}
}

// doChatRequest 执行单次 AI 请求，返回 (结果, 是否429可重试, 错误)
func (c *AIClient) doChatRequest(ctx context.Context, client *http.Client, url string, headers map[string]string, bodyBytes []byte) (string, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", false, errors.New("创建请求失败")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", false, clientDiagnostic("请求AI服务失败", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", false, clientDiagnostic("读取响应失败", err)
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		logx.Error("[AIClient] API返回429限流")
		return "", true, errors.New("AI服务限流(429)")
	}

	if resp.StatusCode != http.StatusOK {
		logx.Errorf("[AIClient] API返回非200状态: %d", resp.StatusCode)
		return "", false, fmt.Errorf("AI服务返回错误(%d)", resp.StatusCode)
	}

	if c.protocol == "anthropic" {
		var anthResp anthropicResponse
		if err := json.Unmarshal(respBody, &anthResp); err != nil {
			return "", false, errors.New("解析Anthropic响应失败")
		}
		if anthResp.Error != nil {
			return "", false, errors.New("Anthropic API错误")
		}
		var texts []string
		for _, block := range anthResp.Content {
			if block.Text != "" {
				texts = append(texts, block.Text)
			}
		}
		return strings.Join(texts, ""), false, nil
	}

	// OpenAI协议
	var openAIResp openAIResponse
	if err := json.Unmarshal(respBody, &openAIResp); err != nil {
		return "", false, errors.New("解析OpenAI响应失败")
	}
	if openAIResp.Error != nil {
		return "", false, errors.New("OpenAI API错误")
	}
	if len(openAIResp.Choices) == 0 {
		return "", false, fmt.Errorf("AI返回结果为空")
	}
	return openAIResp.Choices[0].Message.Content, false, nil
}

// 网络错误可能夹带完整 URL 或响应内容。只保留可供调用方判断的上下文状态。
func clientDiagnostic(stage string, err error) error {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		if errors.Is(err, cause) {
			return fmt.Errorf("%s: %w", stage, cause)
		}
	}
	return errors.New(stage)
}
