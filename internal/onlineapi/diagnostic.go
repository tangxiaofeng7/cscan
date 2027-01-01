package onlineapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
)

// 客户端错误会进入响应、导入状态和计划日志。URL、响应正文及底层错误
// 都可能含凭据，只保留固定分类和标准上下文错误。
func requestFailure(err error, fallback string) error {
	var dns *net.DNSError
	var network net.Error
	switch {
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("第三方请求已取消: %w", context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("第三方请求超时: %w", context.DeadlineExceeded)
	case errors.As(err, &network) && network.Timeout():
		return errors.New("第三方请求超时")
	case errors.As(err, &dns):
		return errors.New("第三方域名解析失败")
	default:
		return errors.New(fallback)
	}
}

// ReportedTotal 保留明确返回的零值，缺失或 null 不能作为零条记录的证据。
func ReportedTotal(total *int) (int, error) {
	if total == nil || *total < 0 {
		return 0, errors.New("第三方响应缺少有效的结果总数")
	}
	return *total, nil
}

func readProviderJSON(client *http.Client, req *http.Request, result any) error {
	resp, err := client.Do(req)
	if err != nil {
		return requestFailure(err, "第三方请求失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode >= 300 && resp.StatusCode <= 599 {
			return fmt.Errorf("第三方请求失败 (HTTP %d)", resp.StatusCode)
		}
		return errors.New("第三方响应状态异常")
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return requestFailure(err, "第三方响应读取失败")
	}
	if err := json.Unmarshal(body, result); err != nil {
		return errors.New("第三方响应解析失败")
	}
	return nil
}
