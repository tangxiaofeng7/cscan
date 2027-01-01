package user

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"

	"cscan/api/internal/middleware"
	"cscan/api/internal/types"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestAvatarUploadChunkedBody(t *testing.T) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", "portrait.png")
	require.NoError(t, err)
	picture := avatarPNG(t)
	_, err = part.Write(picture)
	require.NoError(t, err)
	require.NoError(t, form.Close())

	// 分块请求的 MIME 结束边界后仍可能有数据或读取错误。
	const marker = "private-avatar-read-error"
	padding := make([]byte, (5<<20)+1-body.Len())
	for _, tc := range []struct {
		name string
		tail io.Reader
		code int
	}{
		{"ordinary", bytes.NewReader(nil), 0},
		{"exact limit", bytes.NewReader(padding[:len(padding)-1]), 0},
		{"oversized epilogue", bytes.NewReader(padding), 400},
		{"late read failure", iotest.ErrReader(errors.New(marker)), 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			ctx := context.WithValue(t.Context(), middleware.UserIdKey, primitive.NewObjectID().Hex())
			reader := io.MultiReader(bytes.NewReader(body.Bytes()), tc.tail)
			r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/user/avatar/upload", reader)
			r.TransferEncoding = []string{"chunked"}
			r.Header.Set("Content-Type", form.FormDataContentType())
			require.EqualValues(t, -1, r.ContentLength)
			w := httptest.NewRecorder()
			UserAvatarUploadHandler(nil)(w, r)
			require.Equal(t, http.StatusOK, w.Code)
			require.NotContains(t, w.Body.String(), marker)
			var reply types.AvatarUploadResp
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
			assert.Equal(t, tc.code, reply.Code)
			if tc.code != 0 {
				assert.Empty(t, reply.Avatar)
				assert.NoDirExists(t, avatarUploadDir)
				return
			}
			require.Regexp(t, "^/static/avatars/[a-f0-9-]{36}[.]png$", reply.Avatar)
			saved, err := os.ReadFile(filepath.Join(avatarUploadDir, filepath.Base(reply.Avatar)))
			require.NoError(t, err)
			require.Equal(t, picture, saved)
		})
	}
}
