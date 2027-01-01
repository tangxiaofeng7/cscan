package logic

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"cscan/api/internal/middleware"
	"cscan/api/internal/types"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

type avatarTestFile struct {
	io.Reader
	written            int
	writeErr, closeErr error
	closed             bool
}

func (f *avatarTestFile) Write([]byte) (int, error) { return f.written, f.writeErr }
func (f *avatarTestFile) Close() error {
	f.closed = true
	return f.closeErr
}

func TestAvatarReadAndWriteFailures(t *testing.T) {
	failure := errors.New("private-io-fixture")
	for _, file := range []*avatarTestFile{
		{Reader: io.MultiReader(strings.NewReader("a"), iotest.ErrReader(failure))},
		{Reader: strings.NewReader("abc"), closeErr: failure},
		{Reader: strings.NewReader("ab")},
		{Reader: bytes.NewReader(make([]byte, avatarMaxSize+1))},
	} {
		data, err := readAvatar(file, 3)
		require.Error(t, err)
		require.NotContains(t, err.Error(), failure.Error())
		require.True(t, file.closed)
		require.Nil(t, data)
	}
	for _, file := range []*avatarTestFile{
		{written: 2},
		{written: 1, writeErr: failure},
		{written: 3, closeErr: failure},
	} {
		require.Error(t, writeAvatar(file, []byte("abc")))
		require.True(t, file.closed)
	}
}

func TestAvatarPixelLimit(t *testing.T) {
	// 单像素帧配合较大的逻辑画布，验证真实可解码但超过限制的文件。
	palette := color.Palette{color.Black, color.White}
	var data bytes.Buffer
	require.NoError(t, gif.EncodeAll(&data, &gif.GIF{
		Image:  []*image.Paletted{image.NewPaletted(image.Rect(0, 0, 1, 1), palette)},
		Delay:  []int{0},
		Config: image.Config{Width: 4097, Height: 4096, ColorModel: palette},
	}))
	_, err := gif.Decode(bytes.NewReader(data.Bytes()))
	require.NoError(t, err)
	require.False(t, validAvatarImage(data.Bytes(), ".gif"))
}

func TestAvatarPublicationPreservesExistingFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.MkdirAll(avatarUploadDir, 0700))
	path := filepath.Join(avatarUploadDir, "existing.png")
	require.NoError(t, os.WriteFile(path, []byte("original"), 0600))
	require.Error(t, saveAvatar("existing.png", []byte("new")))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "original", string(got))
	files, err := os.ReadDir(avatarUploadDir)
	require.NoError(t, err)
	require.Len(t, files, 1)
}

func TestAvatarRejectsRedirectedDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("data", 0700))
	redirect := t.TempDir()
	if err := os.Symlink(redirect, avatarUploadDir); err != nil {
		t.Skip("symlink creation unavailable")
	}
	require.Error(t, saveAvatar("new.png", []byte("fixture")))
	files, err := os.ReadDir(redirect)
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestAvatarRejectsDifferentAccount(t *testing.T) {
	ctx := context.WithValue(t.Context(), middleware.UserIdKey, primitive.NewObjectID().Hex())
	result, err := NewUserUpdateAvatarLogic(ctx, nil).Update(primitive.NewObjectID().Hex(),
		&types.UserUpdateAvatarReq{Avatar: "/static/avatars/avatar.png"})
	require.NoError(t, err)
	require.Equal(t, 403, result.Code)
}
