package worker

import (
	"fmt"
	"os"
	"strings"
)

// plaintextTransportOptIn 显式允许安装密钥经明文 http/ws 传输（隔离网络或本机开发）
const plaintextTransportOptIn = "CSCAN_ALLOW_PLAINTEXT"

// ResolveServerAddr 规范化服务端地址并执行传输策略。安装密钥随每个请求与 WebSocket
// 握手发送，因此默认只接受 https/wss；http/ws 需显式设置 CSCAN_ALLOW_PLAINTEXT=1。
// 未带协议的地址按明文处理，同样受该策略约束。
func ResolveServerAddr(raw string) (string, error) {
	addr := strings.TrimSpace(raw)
	if addr == "" {
		return "", fmt.Errorf("server address is required")
	}
	switch {
	case strings.HasPrefix(addr, "https://"), strings.HasPrefix(addr, "wss://"):
		return addr, nil
	case strings.HasPrefix(addr, "http://"), strings.HasPrefix(addr, "ws://"):
	case strings.Contains(addr, "://"):
		return "", fmt.Errorf("unsupported server address scheme: %s", addr)
	default:
		addr = "http://" + addr
	}
	if !plaintextTransportAllowed() {
		scheme, _, _ := strings.Cut(addr, "://")
		return "", fmt.Errorf(
			"refusing plaintext %s:// server address; use https:// or wss://, or set %s=1 on an isolated network",
			scheme, plaintextTransportOptIn)
	}
	return addr, nil
}

func plaintextTransportAllowed() bool {
	return os.Getenv(plaintextTransportOptIn) == "1"
}
