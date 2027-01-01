package user

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/internal/model"

	"github.com/stretchr/testify/require"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func avatarRequest(t *testing.T, userID, filename string, data []byte, extra int) types.AvatarUploadResp {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("file", filename)
	require.NoError(t, err)
	_, err = part.Write(data)
	require.NoError(t, err)
	if extra > 0 {
		require.NoError(t, form.WriteField("padding", strings.Repeat("x", extra)))
	}
	require.NoError(t, form.Close())
	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/avatar/upload", &body)
	if extra > 0 {
		req.ContentLength = -1 // 不能只依靠声明的长度。
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	if userID != "" {
		req = req.WithContext(context.WithValue(req.Context(), middleware.UserIdKey, userID))
	}
	w := httptest.NewRecorder()
	UserAvatarUploadHandler(nil)(w, req)
	var resp types.AvatarUploadResp
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	return resp
}

func avatarPNG(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	require.NoError(t, png.Encode(&data, image.NewGray(image.Rect(0, 0, 2, 2))))
	return data.Bytes()
}

func TestAvatarUploadLimits(t *testing.T) {
	id := primitive.NewObjectID().Hex()
	picture := avatarPNG(t)
	for _, tc := range []struct {
		name, id, filename string
		data               []byte
		extra, code        int
	}{
		{"no account", "", "a.png", picture, 0, 401},
		{"not a WebP", id, "a.webp", []byte("fixture"), 0, 400},
		{"wrong extension", id, "a.webp", picture, 0, 400},
		{"truncated PNG", id, "a.png", picture[:len(picture)-12], 0, 400},
		{"file too large", id, "a.png", make([]byte, (2<<20)+1), 0, 400},
		{"request too large", id, "a.png", picture, 5 << 20, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			resp := avatarRequest(t, tc.id, tc.filename, tc.data, tc.extra)
			require.Equal(t, tc.code, resp.Code)
			require.Empty(t, resp.Avatar)
			require.NoDirExists(t, avatarUploadDir)
		})
	}
}

func TestAvatarUploadFormats(t *testing.T) {
	t.Chdir(t.TempDir())
	picture := image.NewGray(image.Rect(0, 0, 2, 2))
	var jpg, animation bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpg, picture, nil))
	require.NoError(t, gif.Encode(&animation, picture, nil))
	// A single transparent pixel in the lossless WebP container.
	webp, err := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	require.NoError(t, err)
	id := primitive.NewObjectID().Hex()
	for ext, data := range map[string][]byte{
		"png": avatarPNG(t), "jpeg": jpg.Bytes(), "jpg": jpg.Bytes(), "gif": animation.Bytes(), "webp": webp,
	} {
		t.Run(ext, func(t *testing.T) {
			resp := avatarRequest(t, id, "private-name."+strings.ToUpper(ext), data, 0)
			require.Equal(t, 0, resp.Code)
			require.Equal(t, "上传成功", resp.Msg)
			require.Regexp(t, "^/static/avatars/[a-f0-9-]{36}[.]"+ext+"$", resp.Avatar)
			got, err := os.ReadFile(filepath.Join(avatarUploadDir, filepath.Base(resp.Avatar)))
			require.NoError(t, err)
			require.Equal(t, data, got)
		})
	}
}

func avatarLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var output bytes.Buffer
	previous := logx.Reset()
	logx.SetWriter(logx.NewWriter(&output))
	t.Cleanup(func() {
		logx.Reset()
		if previous != nil {
			logx.SetWriter(previous)
		}
	})
	return &output
}

func TestAvatarStorageFailurePrivate(t *testing.T) {
	t.Chdir(t.TempDir())
	logs := avatarLogs(t)
	require.NoError(t, os.Mkdir("data", 0700))
	require.NoError(t, os.WriteFile(avatarUploadDir, []byte("keep"), 0600))
	resp := avatarRequest(t, primitive.NewObjectID().Hex(), "sample.png", avatarPNG(t), 0)
	require.Equal(t, 500, resp.Code)
	require.Empty(t, resp.Avatar)
	require.Equal(t, "头像保存失败，请稍后重试", resp.Msg)
	require.NotContains(t, filepath.ToSlash(logs.String()), "data/avatars")
	existing, err := os.ReadFile(avatarUploadDir)
	require.NoError(t, err)
	require.Equal(t, "keep", string(existing))
}

func TestAvatarUpdateOwnerAndPrivacy(t *testing.T) {
	logs := avatarLogs(t)
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("owner only", func(mt *mtest.T) {
		id := primitive.NewObjectID()
		const marker = "private-avatar-fixture"
		ctx := context.WithValue(mt.Context(), middleware.UserIdKey, id.Hex())
		ctx = context.WithValue(ctx, middleware.ContextKey("sessionVersion"), int64(9))
		body := `{"avatar":"/static/avatars/test.png","userId":"` + primitive.NewObjectID().Hex() + `"}`
		service := &svc.ServiceContext{UserModel: model.NewUserModel(mt.DB)}
		send := func(ctx context.Context) int {
			r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/user/avatar/update", strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			UserUpdateAvatarHandler(service)(w, r)
			require.NotContains(mt, w.Body.String(), marker)
			var resp types.BaseResp
			require.NoError(mt, json.Unmarshal(w.Body.Bytes(), &resp))
			return resp.Code
		}
		mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 1}),
			mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 2, Message: marker}),
			mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0}))
		require.Equal(mt, 0, send(ctx))
		require.Equal(mt, 500, send(ctx))
		require.Equal(mt, 409, send(ctx))
		events := mt.GetAllStartedEvents()
		require.Len(mt, events, 3)
		for _, e := range events {
			write := e.Command.Lookup("updates", "0").Document()
			require.Equal(mt, id, write.Lookup("q", "_id").ObjectID())
			require.Equal(mt, bson.TypeString, write.Lookup("q", "status").Type)
			require.Equal(mt, "enable", write.Lookup("q", "status").StringValue())
			require.Equal(mt, int64(9), write.Lookup("q", "session_version").Int64())
			set := write.Lookup("u", "$set").Document()
			require.Equal(mt, "/static/avatars/test.png", set.Lookup("avatar").StringValue())
			require.Zero(mt, set.Lookup("username").Type)
			require.Zero(mt, set.Lookup("email").Type)
			require.Zero(mt, set.Lookup("phone").Type)
		}
		require.NotContains(mt, logs.String(), marker)
		require.Equal(mt, 401, send(mt.Context()))
		require.Len(mt, mt.GetAllStartedEvents(), 3)
	})
}

func uploadAvatar(t *testing.T, name string, data []byte, extra string, moreFiles ...string) types.AvatarUploadResp {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", name)
	require.NoError(t, err)
	_, err = part.Write(data)
	require.NoError(t, err)
	for _, key := range moreFiles {
		part, err = writer.CreateFormFile(key, "another.png")
		require.NoError(t, err)
		_, err = part.Write(data)
		require.NoError(t, err)
	}
	require.NoError(t, writer.WriteField("extra", extra))
	require.NoError(t, writer.Close())
	req := httptest.NewRequest(http.MethodPost, "/api/v1/user/avatar/upload", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req = req.WithContext(context.WithValue(req.Context(), middleware.UserIdKey, primitive.NewObjectID().Hex()))
	w := httptest.NewRecorder()
	UserAvatarUploadHandler(&svc.ServiceContext{})(w, req)
	var resp types.AvatarUploadResp
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	return resp
}

func TestAvatarRejectsMultipleFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	var payload bytes.Buffer
	require.NoError(t, png.Encode(&payload, image.NewRGBA(image.Rect(0, 0, 1, 1))))
	for _, field := range []string{"file", "other"} {
		got := uploadAvatar(t, "first.png", payload.Bytes(), "", field)
		require.Equal(t, 400, got.Code)
		require.Empty(t, got.Avatar)
	}
	require.NoDirExists(t, avatarUploadDir)
}

func TestAvatarUploadAndRead(t *testing.T) {
	t.Chdir(t.TempDir())
	var imageData bytes.Buffer
	require.NoError(t, png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 4, 4))))
	largePixels := bytes.Clone(imageData.Bytes())
	binary.BigEndian.PutUint32(largePixels[16:20], 4097)
	binary.BigEndian.PutUint32(largePixels[20:24], 4096)
	binary.BigEndian.PutUint32(largePixels[29:33], crc32.ChecksumIEEE(largePixels[12:29]))
	large := uploadAvatar(t, "large.png", largePixels, "")
	require.Equal(t, 400, large.Code)
	require.Contains(t, large.Msg, "尺寸")
	for _, tc := range []struct {
		name  string
		data  []byte
		extra string
	}{
		{"invalid.webp", []byte("not an image"), ""},
		{"wrong.jpg", imageData.Bytes(), ""},
		{"incomplete.png", imageData.Bytes()[:30], ""},
		{"oversized-file.png", make([]byte, (2<<20)+1), ""},
		{"oversized-form.png", imageData.Bytes(), strings.Repeat("a", 5<<20)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := uploadAvatar(t, tc.name, tc.data, tc.extra)
			require.Equal(t, 400, resp.Code)
			require.Empty(t, resp.Avatar)
		})
	}
	resp := uploadAvatar(t, "portrait.PNG", imageData.Bytes(), "")
	require.Zero(t, resp.Code)
	require.True(t, strings.HasPrefix(resp.Avatar, "/static/avatars/"))
	files, err := os.ReadDir(avatarUploadDir)
	require.NoError(t, err)
	require.Len(t, files, 1)
	require.NoError(t, os.WriteFile(filepath.Join(avatarUploadDir, "note.txt"), []byte("private"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(avatarUploadDir, "directory.png"), 0o700))
	serve := AvatarStaticHandler(&svc.ServiceContext{})
	for _, name := range []string{"note.txt", "directory.png", "sub/" + filepath.Base(resp.Avatar)} {
		w := httptest.NewRecorder()
		serve(w, httptest.NewRequest(http.MethodGet, "/static/avatars/"+name, nil))
		require.Equal(t, http.StatusNotFound, w.Code)
	}
	w := httptest.NewRecorder()
	serve(w, httptest.NewRequest(http.MethodGet, resp.Avatar, nil))
	require.Equal(t, http.StatusOK, w.Code)
	require.Equal(t, "image/png", w.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", w.Header().Get("X-Content-Type-Options"))
	require.Equal(t, imageData.Bytes(), w.Body.Bytes())
}

func TestAvatarSupportedFormats(t *testing.T) {
	t.Chdir(t.TempDir())
	pixel := image.NewRGBA(image.Rect(0, 0, 1, 1))
	var jpg, animated bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpg, pixel, nil))
	require.NoError(t, gif.Encode(&animated, pixel, nil))
	// 1×1 WebP 文件。
	webp, err := base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")
	require.NoError(t, err)
	for _, tc := range []struct {
		name, mime string
		data       []byte
	}{
		{"portrait.jpg", "image/jpeg", jpg.Bytes()},
		{"portrait.JPEG", "image/jpeg", jpg.Bytes()},
		{"portrait.gif", "image/gif", animated.Bytes()},
		{"portrait.webp", "image/webp", webp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp := uploadAvatar(t, tc.name, tc.data, "")
			require.Zero(t, resp.Code, resp.Msg)
			handler := AvatarStaticHandler(&svc.ServiceContext{})
			w := httptest.NewRecorder()
			handler(w, httptest.NewRequest(http.MethodHead, resp.Avatar, nil))
			require.Equal(t, http.StatusOK, w.Code)
			require.Equal(t, tc.mime, w.Header().Get("Content-Type"))
			require.Empty(t, w.Body.Bytes())
			w = httptest.NewRecorder()
			handler(w, httptest.NewRequest(http.MethodGet, resp.Avatar, nil))
			require.Equal(t, tc.data, w.Body.Bytes())
		})
	}
}
