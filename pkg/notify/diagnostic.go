package notify

import (
	"context"
	"errors"
	"net/textproto"
	"strconv"
)

// 只有本包的固定原因、已注册渠道名和协议状态码能进入通知记录。
// 不保留底层错误链，其中可能包含认证信息、请求地址或响应正文。
type notifyError string

func (e notifyError) Error() string { return string(e) }

func providerLabel(name string) string {
	if _, ok := providerFactories[name]; ok {
		return name
	}
	return "unknown"
}

func diagnostic(err error) string {
	if reason, ok := err.(receiptError); ok {
		return reason.Error()
	}
	if reason, ok := err.(notifyError); ok {
		return string(reason)
	}
	switch err {
	case context.Canceled:
		return "canceled"
	case context.DeadlineExceeded:
		return "timed out"
	}
	// Provider 可由外部实现，不能格式化其任意错误。
	return "delivery failed"
}

func httpRequestFailure(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	default:
		return notifyError("HTTP request failed")
	}
}

func httpStatusFailure(status int) error {
	if status < 400 || status > 599 {
		return notifyError("HTTP request failed")
	}
	return notifyError("HTTP request failed: " + strconv.Itoa(status))
}

func smtpFailure(reason notifyError, err error) error {
	if err == nil {
		return nil
	}
	if reply, ok := err.(*textproto.Error); ok && reply != nil && reply.Code >= 400 && reply.Code <= 599 {
		return reason + notifyError(": "+strconv.Itoa(reply.Code))
	}
	return reason
}
