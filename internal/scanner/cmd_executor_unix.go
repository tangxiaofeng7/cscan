//go:build !windows

package scanner

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

// setSysProcAttr 设置 Unix 平台进程属性，创建独立进程组以便后续 kill 整棵树
func setSysProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcessTree 杀掉进程及其所有子进程（通过负 PID 向整个进程组发 SIGKILL）
func killProcessTree(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}

// preferOOMKill 提高进程被内存回收选中的概率。该文件只存在于 Linux，写入失败时保持默认顺序。
func preferOOMKill(pid int) {
	_ = os.WriteFile(fmt.Sprintf("/proc/%d/oom_score_adj", pid), []byte("500"), 0)
}

func killedBySystem(err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	return ok && status.Signaled() && status.Signal() == syscall.SIGKILL
}
