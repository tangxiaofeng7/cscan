package response

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/zeromicro/go-zero/core/logx"

	"cscan/pkg/xerr"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// Response 统一响应结构
type Response struct {
	Code int         `json:"code"`
	Msg  string      `json:"msg"`
	Data interface{} `json:"data,omitempty"`
}

// Success 成功响应
func Success(w http.ResponseWriter, data interface{}) {
	httpx.OkJson(w, &Response{
		Code: xerr.OK,
		Msg:  "success",
		Data: data,
	})
}

// SuccessWithMsg 成功响应带消息
func SuccessWithMsg(w http.ResponseWriter, msg string) {
	httpx.OkJson(w, &Response{
		Code: xerr.OK,
		Msg:  msg,
	})
}

// Error 错误响应
func Error(w http.ResponseWriter, err error) {
	var codeErr *xerr.CodeError
	if errors.As(err, &codeErr) {
		httpx.OkJson(w, &Response{
			Code: codeErr.Code,
			Msg:  codeErr.Msg,
		})
		return
	}
	logx.Errorf("internal error: %T", err)
	httpx.OkJson(w, &Response{
		Code: xerr.ServerError,
		Msg:  "系统内部错误，请稍后重试",
	})
}

// ErrorWithCode 指定错误码响应
func ErrorWithCode(w http.ResponseWriter, code int, msg string) {
	if msg == "" {
		msg = xerr.GetMsg(code)
	}
	httpx.OkJson(w, &Response{
		Code: code,
		Msg:  msg,
	})
}

// ParamError 参数错误响应
func ParamError(w http.ResponseWriter, msg string) {
	if msg == "" {
		msg = xerr.GetMsg(xerr.ParamError)
	}
	httpx.OkJson(w, &Response{
		Code: xerr.ParamError,
		Msg:  msg,
	})
}

// WriteJSON encodes before committing a status. Once writing starts a second
// response would corrupt a partial body. Never log payloads or transport errors.
func WriteJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		logx.Error("JSON response encoding failed")
		status = http.StatusInternalServerError
		body = []byte(`{"code":500,"msg":"系统内部错误，请稍后重试"}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if n, err := w.Write(body); err != nil || n != len(body) {
		logx.Error("JSON response write failed")
	}
}

// StatusError uses the same code for the HTTP status and the JSON error.
func StatusError(w http.ResponseWriter, status int, msg string) {
	WriteJSON(w, status, Response{Code: status, Msg: msg})
}
