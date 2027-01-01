//go:build !windows

package worker

import (
	"os"
	"syscall"
)

// lockFile 取得独占锁，已被其他进程持有时返回错误。进程退出后系统自动释放。
func lockFile(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}
