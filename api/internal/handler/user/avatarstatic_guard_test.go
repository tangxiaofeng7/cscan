package user

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const avatarUploadDir = "data/avatars"

func requestStoredAvatar(method, name string, headers http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/static/avatars/"+name, nil)
	if headers != nil {
		r.Header = headers
	}
	w := httptest.NewRecorder()
	AvatarStaticHandler(nil)(w, r)
	return w
}

func requireHiddenAvatar(t *testing.T, name string) {
	t.Helper()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		w := requestStoredAvatar(method, name, nil)
		require.Equal(t, http.StatusNotFound, w.Code)
		require.Empty(t, w.Header().Get("Last-Modified"))
		require.NotContains(t, w.Body.String(), "private-avatar-fixture")
	}
}

func TestAvatarStaticRejectsRedirectedStorage(t *testing.T) {
	for _, component := range []string{"data", "avatars", "file"} {
		t.Run(component, func(t *testing.T) {
			t.Chdir(t.TempDir())
			dir := t.TempDir()
			link, target := "data", dir
			switch component {
			case "data":
				dir = filepath.Join(dir, "avatars")
			case "avatars":
				require.NoError(t, os.Mkdir("data", 0700))
				link = avatarUploadDir
			case "file":
				dir = avatarUploadDir
				link, target = filepath.Join(dir, "portrait.png"), "private.png"
			}
			require.NoError(t, os.MkdirAll(dir, 0700))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "private.png"), avatarPNG(t), 0600))
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlink creation unavailable: %v", err)
			}
			if component == "file" {
				requireHiddenAvatar(t, "portrait.png")
			} else {
				requireHiddenAvatar(t, "private.png")
			}
		})
	}
}

func TestAvatarStaticRejectsInvalidStorage(t *testing.T) {
	t.Chdir(t.TempDir())
	requireHiddenAvatar(t, "missing.png")
	require.NoDirExists(t, "data")
	require.NoError(t, os.MkdirAll(avatarUploadDir, 0700))
	picture := avatarPNG(t)
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"empty.png", nil},
		{"note.png", []byte("private-avatar-fixture")},
		{"wrong.jpg", picture},
		{"truncated.png", picture[:len(picture)-12]},
		{"oversized.png", append(bytes.Clone(picture), make([]byte, 2<<20)...)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(filepath.Join(avatarUploadDir, tc.name), tc.data, 0600))
			requireHiddenAvatar(t, tc.name)
		})
	}
}

func TestAvatarStaticRechecksContentAndPreservesHTTP(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.MkdirAll(avatarUploadDir, 0700))
	const name = "portrait-1.PNG"
	path := filepath.Join(avatarUploadDir, name)
	picture := avatarPNG(t)
	require.NoError(t, os.WriteFile(path, picture, 0600))
	info, err := os.Stat(path)
	require.NoError(t, err)
	head := requestStoredAvatar(http.MethodHead, name, nil)
	require.Equal(t, http.StatusOK, head.Code)
	require.Empty(t, head.Body.Bytes())
	require.Equal(t, "image/png", head.Header().Get("Content-Type"))
	modified := head.Header().Get("Last-Modified")
	require.NotEmpty(t, modified)
	conditional := http.Header{"If-Modified-Since": {modified}}
	require.Equal(t, http.StatusNotModified, requestStoredAvatar(http.MethodGet, name, conditional).Code)
	part := requestStoredAvatar(http.MethodGet, name, http.Header{"Range": {"bytes=0-3"}})
	require.Equal(t, http.StatusPartialContent, part.Code)
	require.Equal(t, picture[:4], part.Body.Bytes())
	require.Equal(t, http.StatusMethodNotAllowed, requestStoredAvatar(http.MethodPost, name, nil).Code)

	// 同名、同长度、同修改时间的文件也必须重新核验内容。
	broken := bytes.Clone(picture)
	broken[len(broken)-1] ^= 1
	require.NoError(t, os.WriteFile(path, broken, 0600))
	require.NoError(t, os.Chtimes(path, info.ModTime(), info.ModTime()))
	requireHiddenAvatar(t, name)
	require.Equal(t, http.StatusNotFound, requestStoredAvatar(http.MethodGet, name, conditional).Code)
	require.NoError(t, os.WriteFile(path, picture, 0600))
	require.Equal(t, picture, requestStoredAvatar(http.MethodGet, name, nil).Body.Bytes())
}
