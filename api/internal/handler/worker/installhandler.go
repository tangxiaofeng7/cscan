package worker

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"cscan/api/internal/logic"
	"cscan/api/internal/svc"
	"cscan/api/internal/types"
	"cscan/pkg/response"

	"github.com/zeromicro/go-zero/rest/httpx"
)

// WorkerInstallCommandHandler 获取Worker安装命令
func WorkerInstallCommandHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return installMetadataHandler(svcCtx, os.Stat)
}

func installMetadataHandler(svcCtx *svc.ServiceContext, stat func(string) (os.FileInfo, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.WorkerInstallCommandReq
		if err := httpx.Parse(r, &req); err != nil {
			http.Error(w, "请求参数格式错误", http.StatusBadRequest)
			return
		}

		l := logic.NewWorkerInstallLogic(r.Context(), svcCtx)
		resp, err := l.GetInstallCommand(&req)
		if err != nil {
			http.Error(w, "无法获取安装信息", http.StatusBadRequest)
		} else {
			// Legacy links omit the architecture. Use the download handler's
			// lookup so an absent optional file is never advertised.
			if resp.Code == 0 {
				if _, path := workerDownloadFile("linux", runtime.GOARCH, stat); path == "" {
					delete(resp.Commands, "linux")
					delete(resp.Commands, "linux_daemon")
				}
				if _, path := workerDownloadFile("windows", runtime.GOARCH, stat); path == "" {
					delete(resp.Commands, "windows")
					delete(resp.Commands, "windows_cmd")
				}
			}
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// WorkerRefreshKeyHandler 刷新安装密钥
func WorkerRefreshKeyHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		l := logic.NewWorkerInstallLogic(r.Context(), svcCtx)
		resp, err := l.RefreshInstallKey()
		if err != nil {
			http.Error(w, "无法确认密钥刷新结果", http.StatusBadRequest)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

// WorkerValidateKeyHandler 验证安装密钥（Worker调用）
func WorkerValidateKeyHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req types.WorkerValidateKeyReq
		if err := httpx.Parse(r, &req); err != nil {
			response.StatusError(w, http.StatusBadRequest, "节点验证参数格式错误")
			return
		}

		l := logic.NewWorkerInstallLogic(r.Context(), svcCtx)
		resp, err := l.ValidateInstallKey(&req)
		if err != nil {
			http.Error(w, "无法验证密钥", http.StatusBadRequest)
		} else {
			httpx.OkJsonCtx(r.Context(), w, resp)
		}
	}
}

func workerDownloadFile(osType, arch string, stat func(string) (os.FileInfo, error)) (string, string) {
	// Both values are platform names, never path components supplied by a client.
	if !validPlatformName(osType) || !validPlatformName(arch) {
		return "", ""
	}
	filename := "cscan-worker"
	if osType == "windows" {
		filename = "cscan-worker.exe"
	}
	for _, path := range []string{
		filepath.Join("bin", osType+"_"+arch, filename),
		filepath.Join("bin", filename),
		filename,
		filepath.Join("/app", filename),
	} {
		if info, err := stat(path); err == nil {
			if info.Mode().IsRegular() {
				return filename, path
			}
			break
		}
	}
	return filename, ""
}

func validPlatformName(value string) bool {
	return len(value) > 0 && len(value) <= 32 && strings.IndexFunc(value, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_')
	}) < 0
}

// WorkerDownloadHandler Worker二进制下载
func WorkerDownloadHandler(svcCtx *svc.ServiceContext) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// 获取请求参数
		osType := r.URL.Query().Get("os")
		arch := r.URL.Query().Get("arch")

		// 默认值
		if osType == "" {
			osType = runtime.GOOS
		}
		if arch == "" {
			arch = runtime.GOARCH
		}

		filename, binaryPath := workerDownloadFile(osType, arch, os.Stat)
		if binaryPath == "" {
			http.Error(w, "Worker binary not found", http.StatusNotFound)
			return
		}

		// 打开文件
		file, err := os.Open(binaryPath)
		if err != nil {
			http.Error(w, "Failed to open binary", http.StatusInternalServerError)
			return
		}
		defer file.Close()

		// 获取文件信息
		fileInfo, err := file.Stat()
		if err != nil || !fileInfo.Mode().IsRegular() {
			http.Error(w, "Failed to get binary metadata", http.StatusInternalServerError)
			return
		}

		// 设置响应头
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment; filename="+filename)
		w.Header().Set("Content-Length", fmt.Sprintf("%d", fileInfo.Size()))

		// 发送文件
		io.Copy(w, file)
	}
}
