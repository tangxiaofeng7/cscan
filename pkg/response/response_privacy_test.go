package response

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"cscan/pkg/xerr"
	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
)

func TestResponseErrorPrivacy(t *testing.T) {
	var logs bytes.Buffer
	previous := logx.Reset()
	defer logx.SetWriter(previous)
	logx.SetWriter(logx.NewWriter(&logs))
	w := httptest.NewRecorder()
	const detail = "private-fixture-response"
	Error(w, errors.New(detail))
	var response Response
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
	require.EqualValues(t, xerr.ServerError, response.Code)
	require.Equal(t, "系统内部错误，请稍后重试", response.Msg)
	require.Nil(t, response.Data)
	require.NotContains(t, w.Body.String(), detail)
	require.NotEmpty(t, logs.String())
	require.NotContains(t, logs.String(), detail)
}
