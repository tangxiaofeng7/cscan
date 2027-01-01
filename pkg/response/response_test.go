package response

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cscan/pkg/xerr"
)

func readResponse(t *testing.T, w *httptest.ResponseRecorder) Response {
	t.Helper()
	var result Response
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal("invalid JSON response")
	}
	return result
}

func TestSuccess(t *testing.T) {
	w := httptest.NewRecorder()
	data := map[string]interface{}{"key": "value"}

	Success(w, data)

	if w.Code != http.StatusOK {
		t.Errorf("期望状态码 200，实际 %d", w.Code)
	}

	resp := readResponse(t, w)

	if resp.Code != xerr.OK {
		t.Errorf("期望 code=0，实际 %d", resp.Code)
	}
	if resp.Msg != "success" {
		t.Errorf("期望 msg=success，实际 %s", resp.Msg)
	}
	if resp.Data == nil {
		t.Error("期望 data 不为空")
	}
}

func TestSuccessWithMsg(t *testing.T) {
	w := httptest.NewRecorder()
	customMsg := "操作成功"

	SuccessWithMsg(w, customMsg)

	resp := readResponse(t, w)

	if resp.Code != xerr.OK {
		t.Errorf("期望 code=0，实际 %d", resp.Code)
	}
	if resp.Msg != customMsg {
		t.Errorf("期望 msg=%s，实际 %s", customMsg, resp.Msg)
	}
}

func TestError_WithCodeError(t *testing.T) {
	w := httptest.NewRecorder()
	err := xerr.NewCodeError(xerr.UserNotFound)

	Error(w, err)

	resp := readResponse(t, w)

	if resp.Code != xerr.UserNotFound {
		t.Errorf("期望 code=%d，实际 %d", xerr.UserNotFound, resp.Code)
	}
	if resp.Msg != xerr.GetMsg(xerr.UserNotFound) {
		t.Errorf("期望错误消息匹配")
	}
}

func TestError_WithGenericError(t *testing.T) {
	w := httptest.NewRecorder()
	err := errors.New("generic error")

	Error(w, err)

	resp := readResponse(t, w)

	if resp.Code != xerr.ServerError {
		t.Errorf("期望 code=%d，实际 %d", xerr.ServerError, resp.Code)
	}
	if resp.Msg != "系统内部错误，请稍后重试" {
		t.Errorf("期望默认错误消息")
	}
}

func TestErrorWrappedCodeDoesNotExposeContext(t *testing.T) {
	w := httptest.NewRecorder()
	cause := xerr.NewCodeError(xerr.UserNotFound)
	Error(w, fmt.Errorf("private diagnostic: %w", cause))
	var resp Response
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Code != cause.Code || resp.Msg != cause.Msg || resp.Data != nil {
		t.Fatalf("wrapped error changed the public response: %+v", resp)
	}
}

func TestErrorWithCode(t *testing.T) {
	w := httptest.NewRecorder()

	ErrorWithCode(w, xerr.ParamError, "自定义参数错误")

	resp := readResponse(t, w)

	if resp.Code != xerr.ParamError {
		t.Errorf("期望 code=%d，实际 %d", xerr.ParamError, resp.Code)
	}
	if resp.Msg != "自定义参数错误" {
		t.Errorf("期望自定义消息，实际 %s", resp.Msg)
	}
}

func TestErrorWithCode_EmptyMsg(t *testing.T) {
	w := httptest.NewRecorder()

	ErrorWithCode(w, xerr.Unauthorized, "")

	resp := readResponse(t, w)

	if resp.Code != xerr.Unauthorized {
		t.Errorf("期望 code=%d，实际 %d", xerr.Unauthorized, resp.Code)
	}
	if resp.Msg == "" {
		t.Error("期望使用默认消息")
	}
}

func TestParamError(t *testing.T) {
	w := httptest.NewRecorder()

	ParamError(w, "缺少必填字段")

	resp := readResponse(t, w)

	if resp.Code != xerr.ParamError {
		t.Errorf("期望 code=%d，实际 %d", xerr.ParamError, resp.Code)
	}
	if resp.Msg != "缺少必填字段" {
		t.Errorf("期望自定义消息，实际 %s", resp.Msg)
	}
}

func TestParamError_EmptyMsg(t *testing.T) {
	w := httptest.NewRecorder()

	ParamError(w, "")

	resp := readResponse(t, w)

	if resp.Code != xerr.ParamError {
		t.Errorf("期望 code=%d，实际 %d", xerr.ParamError, resp.Code)
	}
	if resp.Msg == "" {
		t.Error("期望使用默认参数错误消息")
	}
}

func TestResponse_JSONStructure(t *testing.T) {
	resp := Response{
		Code: 0,
		Msg:  "success",
		Data: map[string]string{"key": "value"},
	}

	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatalf("JSON 序列化失败: %v", err)
	}

	var unmarshaled Response
	if err := json.Unmarshal(b, &unmarshaled); err != nil {
		t.Fatalf("JSON 反序列化失败: %v", err)
	}

	if unmarshaled.Code != resp.Code {
		t.Errorf("code 不匹配")
	}
	if unmarshaled.Msg != resp.Msg {
		t.Errorf("msg 不匹配")
	}
}

func TestResponse_OmitEmptyData(t *testing.T) {
	resp := Response{
		Code: 0,
		Msg:  "success",
		Data: nil,
	}

	b, err := json.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "data") {
		t.Error("期望 data 字段被 omitempty 省略")
	}
}

type failedResponse struct {
	*httptest.ResponseRecorder
	headers, writes int
	short           bool
}

func (w *failedResponse) WriteHeader(status int) {
	w.headers++
	w.ResponseRecorder.WriteHeader(status)
}
func (w *failedResponse) Write(body []byte) (int, error) {
	w.writes++
	if w.short {
		return len(body) - 1, nil
	}
	return 0, errors.New("fixture-private-transport")
}

func TestWriteJSONFailure(t *testing.T) {
	for _, tc := range []struct {
		name  string
		short bool
	}{{"short", true}, {"write error", false}} {
		t.Run(tc.name, func(t *testing.T) {
			w := &failedResponse{ResponseRecorder: httptest.NewRecorder(), short: tc.short}
			StatusError(w, http.StatusForbidden, "拒绝访问")
			if w.Code != http.StatusForbidden || w.headers != 1 || w.writes != 1 {
				t.Errorf("unexpected response %d, headers %d, writes %d", w.Code, w.headers, w.writes)
			}
		})
	}
	t.Run("encoding error", func(t *testing.T) {
		w := httptest.NewRecorder()
		WriteJSON(w, http.StatusOK, map[string]any{"private": "fixture-private", "invalid": make(chan int)})
		result := readResponse(t, w)
		if w.Code != http.StatusInternalServerError || result.Code != w.Code || result.Msg != "系统内部错误，请稍后重试" || result.Data != nil || strings.Contains(w.Body.String(), "fixture-private") {
			t.Error("invalid JSON error fallback")
		}
	})
}
