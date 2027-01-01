package egress

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"
)

// DohURL 经出口解析域名所用的 DoH 地址；443 端口对 HTTP 与 SOCKS 代理都是通行端口。
// 使用 1.1.1.1 的 IP 端点：它直接返回 application/dns-message，且本身无需再做一次
// 引导解析（cloudflare.com/dns-query 是营销域名，会 301 跳转，不是 DoH 端点）。
var DohURL = "https://1.1.1.1/dns-query"

const (
	dohTimeout    = 10 * time.Second
	dohMaxMessage = 64 * 1024
)

// Resolver 返回任务出口对应的解析器；未设置出口时为系统解析器。
func Resolver(ctx context.Context) *net.Resolver {
	return FromContext(ctx).resolver()
}

// LookupIP 等价于 net.LookupIP，查询经任务的出口发出；未设置出口时直连。
func LookupIP(ctx context.Context, host string) ([]net.IP, error) {
	addrs, err := Resolver(ctx).LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	ips := make([]net.IP, len(addrs))
	for i, addr := range addrs {
		ips[i] = addr.IP
	}
	return ips, nil
}

// LookupCNAME 等价于 net.LookupCNAME，查询经任务的出口发出；未设置出口时直连。
func LookupCNAME(ctx context.Context, host string) (string, error) {
	return Resolver(ctx).LookupCNAME(ctx, host)
}

func (r *Route) resolver() *net.Resolver {
	if r == nil {
		return net.DefaultResolver
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.dns == nil {
		r.dns = &net.Resolver{PreferGo: true, Dial: r.dohDial}
	}
	return r.dns
}

// dohDial 返回按 RFC 7766 分帧的流，每条报文经 DoH 发出；解析器按流分帧，与请求的网络类型无关。
func (r *Route) dohDial(ctx context.Context, _, _ string) (net.Conn, error) {
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		for {
			query, err := readFrame(server)
			if err != nil {
				return
			}
			reply, err := r.dohExchange(ctx, query)
			if err != nil {
				return
			}
			if _, err := server.Write(lengthPrefixed(reply)); err != nil {
				return
			}
		}
	}()
	return client, nil
}

func readFrame(reader io.Reader) ([]byte, error) {
	var header [2]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return nil, err
	}
	frame := make([]byte, binary.BigEndian.Uint16(header[:]))
	_, err := io.ReadFull(reader, frame)
	return frame, err
}

func lengthPrefixed(frame []byte) []byte {
	out := make([]byte, 2+len(frame))
	binary.BigEndian.PutUint16(out, uint16(len(frame)))
	copy(out[2:], frame)
	return out
}

// dohTransport 不记入 HTTP 审计：解析请求量大且不含目标信息，会挤占审计窗口。
func (r *Route) dohTransport() *http.Transport {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.doh == nil {
		dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
			return r.DialContext(Unaudited(ctx), network, addr)
		}
		r.doh = &http.Transport{DialContext: dial, TLSHandshakeTimeout: Timeout, MaxIdleConnsPerHost: 4}
		if proxyRoots != nil {
			r.doh.TLSClientConfig = &tls.Config{RootCAs: proxyRoots()}
		}
	}
	return r.doh
}

func (r *Route) dohExchange(ctx context.Context, query []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, dohTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, DohURL, bytes.NewReader(query))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/dns-message")
	request.Header.Set("Accept", "application/dns-message")
	resp, err := r.dohTransport().RoundTrip(request)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DoH 返回 HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, dohMaxMessage))
}
