package logic

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime/multipart"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"cscan/api/internal/middleware"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/xerr"

	"github.com/google/uuid"
	"github.com/zeromicro/go-zero/core/logx"
	"go.mongodb.org/mongo-driver/mongo"
	_ "golang.org/x/image/webp"
)

// avatarUploadDir 头像本地存储目录（相对于工作目录）
const avatarUploadDir = "data/avatars"

// avatarURLPrefix 头像访问 URL 前缀
const avatarURLPrefix = "/static/avatars"

// avatarMaxSize 头像文件最大字节数（2MB）
const avatarMaxSize = 2 << 20

// 压缩文件大小不能限制解码后的内存占用，先校验像素总数。
const avatarMaxPixels = 4096 * 4096

// avatarAllowedExts 允许的扩展名
var avatarAllowedExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".gif": true, ".webp": true}

var avatarFile = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}\.[A-Za-z]{3,4}$`)

// AvatarFileType 校验本地头像文件名并返回响应使用的图像类型。
func AvatarFileType(name string) string {
	if !avatarFile.MatchString(name) {
		return ""
	}
	ext := strings.ToLower(filepath.Ext(name))
	if !avatarAllowedExts[ext] {
		return ""
	}
	if ext == ".jpg" {
		return "jpeg"
	}
	return ext[1:]
}

func validAvatar(value string) bool {
	name, ok := strings.CutPrefix(value, avatarURLPrefix+"/")
	return ok && AvatarFileType(name) != ""
}

// UserAvatarUploadLogic 头像上传逻辑
type UserAvatarUploadLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUserAvatarUploadLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UserAvatarUploadLogic {
	return &UserAvatarUploadLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UserAvatarUploadLogic) Upload(header *multipart.FileHeader) (*types.AvatarUploadResp, error) {
	if middleware.GetUserId(l.ctx) == "" {
		return nil, xerr.NewCodeErrorMsg(xerr.Unauthorized, "未认证")
	}
	if header == nil {
		return nil, xerr.NewParamError("头像文件为空")
	}
	if header.Size > avatarMaxSize {
		return nil, xerr.NewParamError("头像文件不能超过2MB")
	}

	ext := strings.ToLower(filepath.Ext(header.Filename))
	if !avatarAllowedExts[ext] {
		return nil, xerr.NewParamError("仅支持 jpg/jpeg/png/gif/webp 格式")
	}

	src, err := header.Open()
	if err != nil {
		return nil, xerr.NewServerError("头像读取失败，请稍后重试")
	}
	data, err := readAvatar(src, header.Size)
	if err != nil {
		return nil, err
	}
	if !validAvatarImage(data, ext) {
		return nil, xerr.NewParamError("文件不是有效的图片或图片尺寸过大")
	}

	id, err := uuid.NewRandom()
	if err != nil {
		return nil, xerr.NewServerError("头像保存失败，请稍后重试")
	}
	filename := id.String() + ext
	if err := saveAvatar(filename, data); err != nil {
		logx.Errorf("[UserAvatarUpload] save failed: %T", err)
		return nil, xerr.NewServerError("头像保存失败，请稍后重试")
	}

	avatarURL := avatarURLPrefix + "/" + filename
	return &types.AvatarUploadResp{
		Code:   0,
		Msg:    "上传成功",
		Avatar: avatarURL,
	}, nil
}

// 校验和保存使用同一份有限大小的字节，不需要重读或回绕临时文件。
func readAvatar(src io.ReadCloser, expected int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(src, avatarMaxSize+1))
	closeErr := src.Close()
	if err != nil || closeErr != nil {
		return nil, xerr.NewServerError("头像读取失败，请稍后重试")
	}
	if len(data) > avatarMaxSize {
		return nil, xerr.NewParamError("头像文件不能超过2MB")
	}
	if int64(len(data)) != expected {
		return nil, xerr.NewParamError("头像文件不完整")
	}
	return data, nil
}

func validAvatarImage(data []byte, ext string) bool {
	if ext == ".jpg" {
		ext = ".jpeg"
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || "."+format != ext || cfg.Width <= 0 || cfg.Height <= 0 ||
		cfg.Width > avatarMaxPixels/cfg.Height {
		return false
	}
	_, _, err = image.Decode(bytes.NewReader(data))
	return err == nil
}

// 读写都从工作目录逐层打开，不能将重定向后的 data 或 avatars 当作可信根目录。
func openAvatarDir(create bool) (*os.Root, error) {
	base, err := os.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	for _, dir := range strings.Split(avatarUploadDir, "/") {
		child, err := openAvatarSubdir(base, dir, create)
		_ = base.Close()
		if err != nil {
			return nil, err
		}
		base = child
	}
	return base, nil
}

func openAvatarSubdir(base *os.Root, dir string, create bool) (*os.Root, error) {
	if create {
		if err := base.Mkdir(dir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	info, err := base.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid avatar directory")
	}
	child, err := base.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	opened, err := child.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		_ = child.Close()
		return nil, errors.New("avatar directory changed")
	}
	return child, nil
}

// StoredAvatar 仅返回通过校验的字节快照，避免校验后再次读取已变化的文件。
type StoredAvatar struct {
	Data    []byte
	Format  string
	ModTime time.Time
}

func ReadAvatarFile(ctx context.Context, filename string) (*StoredAvatar, error) {
	format := AvatarFileType(filename)
	if format == "" {
		return nil, os.ErrNotExist
	}
	root, err := openAvatarDir(false)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(filename)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > avatarMaxSize {
		return nil, os.ErrNotExist
	}
	file, err := root.Open(filename)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() != info.Size() {
		_ = file.Close()
		return nil, os.ErrNotExist
	}
	data, err := readAvatar(file, opened.Size())
	if err != nil || !validStoredAvatar(ctx, data, format) {
		return nil, os.ErrNotExist
	}
	return &StoredAvatar{Data: data, Format: format, ModTime: opened.ModTime()}, nil
}

// 公开读取仅缓存校验结果。以内容摘要首字节选槽，命中时核对完整摘要和格式。
type avatarCheck struct {
	digest [sha256.Size]byte
	format string
	valid  bool
}

var avatarChecks [256]atomic.Pointer[avatarCheck]
var avatarDecodeSlot = make(chan struct{}, 1)

func validStoredAvatar(ctx context.Context, data []byte, format string) bool {
	digest := sha256.Sum256(data)
	slot := &avatarChecks[digest[0]]
	if cached := slot.Load(); cached != nil && cached.digest == digest && cached.format == format {
		return cached.valid
	}
	// 只限制未命中的完整解码，避免多个大图同时分配像素缓冲。
	select {
	case <-ctx.Done():
		return false
	case avatarDecodeSlot <- struct{}{}:
		defer func() { <-avatarDecodeSlot }()
	}
	if cached := slot.Load(); cached != nil && cached.digest == digest && cached.format == format {
		return cached.valid
	}
	valid := validAvatarImage(data, "."+format)
	slot.Store(&avatarCheck{digest: digest, format: format, valid: valid})
	return valid
}

func saveAvatar(filename string, data []byte) error {
	root, err := openAvatarDir(true)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	// 在同一目录完成写入和关闭后，原子发布到不存在的名称，绝不替换已有文件。
	tmp := "." + filename + ".tmp"
	dst, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer func() {
		if err := root.Remove(tmp); err != nil {
			logx.Errorf("[UserAvatarUpload] cleanup failed: %T", err)
		}
	}()
	if err := writeAvatar(dst, data); err != nil {
		return err
	}
	return root.Link(tmp, filename)
}

func writeAvatar(dst io.WriteCloser, data []byte) error {
	n, err := dst.Write(data)
	closeErr := dst.Close()
	if err != nil {
		return err
	}
	if n != len(data) {
		return io.ErrShortWrite
	}
	return closeErr
}

// UserUpdateAvatarLogic 更新当前登录用户头像逻辑
type UserUpdateAvatarLogic struct {
	logx.Logger
	ctx    context.Context
	svcCtx *svc.ServiceContext
}

func NewUserUpdateAvatarLogic(ctx context.Context, svcCtx *svc.ServiceContext) *UserUpdateAvatarLogic {
	return &UserUpdateAvatarLogic{
		Logger: logx.WithContext(ctx),
		ctx:    ctx,
		svcCtx: svcCtx,
	}
}

func (l *UserUpdateAvatarLogic) Update(userId string, req *types.UserUpdateAvatarReq) (*types.BaseResp, error) {
	owner := middleware.GetUserId(l.ctx)
	if owner == "" || userId == "" {
		return &types.BaseResp{Code: 401, Msg: "未认证"}, nil
	}
	if userId != owner {
		return &types.BaseResp{Code: 403, Msg: "仅可更新本人头像"}, nil
	}
	if req == nil || req.Avatar == "" {
		return &types.BaseResp{Code: 400, Msg: "头像地址不能为空"}, nil
	}

	if !validAvatar(req.Avatar) {
		return &types.BaseResp{Code: 400, Msg: "非法的头像地址"}, nil
	}

	if err := l.svcCtx.UserModel.UpdateProfileFields(l.ctx, owner, middleware.GetSessionVersion(l.ctx), "", nil, nil, &req.Avatar); err != nil {
		if errors.Is(err, mongo.ErrNoDocuments) {
			return userChanged(), nil
		}
		logx.Errorf("[UserUpdateAvatar] update failed: %T", err)
		return &types.BaseResp{Code: 500, Msg: "更新头像失败"}, nil
	}

	return &types.BaseResp{Code: 0, Msg: "更新成功"}, nil
}
