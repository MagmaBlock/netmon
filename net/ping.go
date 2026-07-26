package net

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	stdnet "net"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// IPFamily 控制系统 ping 使用自动地址族、IPv4 或 IPv6。
type IPFamily uint8

const (
	IPFamilyAuto IPFamily = iota
	IPFamilyV4
	IPFamilyV6
)

// PingResult 是一次 ping 的输出行
type PingResult struct {
	Line string
}

// ICMPLine 解析后的结构化单行结果
type ICMPLine struct {
	Raw   string
	MS    float64
	OK    bool
	HasMS bool
}

var (
	// macOS/Linux: "64 bytes from ... time=12.3 ms" / "time=12.3 ms"
	reTimeML = regexp.MustCompile(`time[=<]([\d.]+)\s*ms`)
	// Windows: "时间=12ms" / "时间=12ms" (中文) / "time=12ms" (英文)
	reTimeWin = regexp.MustCompile(`(?i)(?:时间|time)[=<](\d+)\s*ms`)
)

// Ping 启动系统 ping 流式读取，将原始行通过 ch 发出，ctx 控制停止。
// family 为 IPFamilyAuto 时不向系统命令添加地址族参数。
// 返回的 error 仅表示启动失败。
func Ping(ctx context.Context, host string, family IPFamily, ch chan string) error {
	name, args := pingCommand(host, family)
	cmd := exec.CommandContext(ctx, name, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 ping 失败: %w", err)
	}
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(localReader(stdout))
		sc.Buffer(make([]byte, 0, 4096), 64*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			select {
			case <-ctx.Done():
				return
			case ch <- line:
			}
		}
		_ = cmd.Wait()
	}()
	return nil
}

func pingCommand(host string, family IPFamily) (string, []string) {
	return pingCommandForOS(runtime.GOOS, host, family)
}

func pingCommandForOS(goos, host string, family IPFamily) (string, []string) {
	switch goos {
	case "windows":
		switch family {
		case IPFamilyV4:
			return "ping", []string{"-t", "-4", host}
		case IPFamilyV6:
			return "ping", []string{"-t", "-6", host}
		default:
			return "ping", []string{"-t", host}
		}
	case "darwin":
		// macOS 分别提供 ping(IPv4) 与 ping6(IPv6)，没有统一的 -4/-6 参数。
		if family == IPFamilyV6 {
			return "ping6", []string{host}
		}
		return "ping", []string{host}
	default:
		switch family {
		case IPFamilyV4:
			return "ping", []string{"-4", host}
		case IPFamilyV6:
			return "ping", []string{"-6", host}
		default:
			return "ping", []string{host}
		}
	}
}

// ParseICMPLine 解析一行 ping 输出为结构化结果
func ParseICMPLine(line string) ICMPLine {
	r := ICMPLine{Raw: line}
	if runtime.GOOS == "windows" {
		if m := reTimeWin.FindStringSubmatch(line); len(m) > 1 {
			fmt.Sscanf(m[1], "%f", &r.MS)
			r.OK = true
			r.HasMS = true
		}
		if strings.Contains(line, "请求超时") || strings.Contains(line, "Request timed out") {
			r.HasMS = false
		}
	} else {
		if m := reTimeML.FindStringSubmatch(line); len(m) > 1 {
			fmt.Sscanf(m[1], "%f", &r.MS)
			r.OK = true
			r.HasMS = true
		}
		if strings.Contains(line, "Request timeout") || strings.Contains(line, " Destination Host Unreachable") {
			r.HasMS = false
		}
	}
	return r
}

// TCPPing 持续对 host:port 做 TCP 连通性测试，结果通过 ch 发出，直到 ctx 取消。
func TCPPing(ctx context.Context, host string, port int, proxyConfig ProxyConfig, ch chan string) {
	addr := stdnet.JoinHostPort(host, strconv.Itoa(port))
	if proxyConfig.Mode == ProxyModeSystem && !proxyConfig.Resolved {
		detected, err := DetectSystemProxy(ctx, host, port)
		if err == nil {
			proxyConfig = detected
		} else {
			proxyConfig = ProxyConfig{Mode: ProxyModeSystem, Resolved: true}
		}
	}

	seq := 0
	for {
		seq++
		select {
		case <-ctx.Done():
			close(ch)
			return
		default:
		}
		start := time.Now()
		attemptCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		conn, usedProxy, err := DialTCP(attemptCtx, addr, proxyConfig)
		path := "直连"
		if usedProxy {
			path = "代理"
			if port == 443 {
				path = "代理/TLS"
				if err == nil {
					err = verifyProxyTarget(attemptCtx, conn, host)
				}
			}
		}
		cancel()
		ms := time.Since(start).Seconds() * 1000
		if conn != nil {
			_ = conn.Close()
		}
		ts := time.Now().Format("15:04:05")
		var line string
		if err == nil {
			line = fmt.Sprintf(" [%s] seq=%-4d %s:%d   连通[%s]   %6.0f ms", ts, seq, host, port, path, ms)
		} else {
			line = fmt.Sprintf(" [%s] seq=%-4d %s:%d   超时/失败[%s]", ts, seq, host, port, path)
		}
		select {
		case <-ctx.Done():
			close(ch)
			return
		case ch <- line:
		}
		// 等待 1 秒（可被打断）
		select {
		case <-ctx.Done():
			close(ch)
			return
		case <-time.After(time.Second):
		}
	}
}

func verifyProxyTarget(ctx context.Context, conn stdnet.Conn, host string) error {
	// CONNECT/SOCKS 成功可能只代表本地代理接受了请求。对默认的 443
	// 目标继续完成 TLS 握手，确保计时覆盖代理到远端的实际链路。
	tlsConn := tls.Client(conn, &tls.Config{
		ServerName:         host,
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // 这里只验证远端握手可达性，不做证书诊断。
	})
	return tlsConn.HandshakeContext(ctx)
}

// Stop 用于 io.Discard 占位，避免未使用 import
var _ = io.Discard
