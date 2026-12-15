package net

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	stdnet "net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ProxyMode 控制 TCP Ping 是否使用系统代理。
type ProxyMode uint8

const (
	// ProxyModeSystem 检测系统代理；未检测到或检测失败时直连。
	ProxyModeSystem ProxyMode = iota
	// ProxyModeDirect 始终直连。
	ProxyModeDirect
)

// ProxyConfig 是一次 TCP Ping 使用的代理配置。零值表示尚未检测的系统代理。
type ProxyConfig struct {
	Mode     ProxyMode
	URL      string
	Resolved bool
}

// 系统代理检测会调用 scutil / PowerShell，冷启动可能较慢。
// 配置页和真正开始测速会各检测一次，缓存可以避免同样的等待叠加两次。
const (
	osProxyCacheTTL      = 30 * time.Second
	osProxyCacheErrorTTL = 5 * time.Second
)

type osProxyCacheEntry struct {
	url     *url.URL
	err     error
	expires time.Time
}

var osProxyCache = struct {
	sync.Mutex
	entries map[string]osProxyCacheEntry
}{entries: make(map[string]osProxyCacheEntry)}

// cachedOSProxy 缓存系统级代理检测结果。
// key 在 macOS 用端口（系统代理设置与目标主机无关），Windows 用完整目标
// （PAC / 例外列表可能随 URL 变化）。
func cachedOSProxy(key string, detect func() (*url.URL, error)) (*url.URL, error) {
	now := time.Now()
	osProxyCache.Lock()
	if entry, ok := osProxyCache.entries[key]; ok && now.Before(entry.expires) {
		osProxyCache.Unlock()
		return entry.url, entry.err
	}
	osProxyCache.Unlock()

	proxyURL, err := detect()

	ttl := osProxyCacheTTL
	if err != nil {
		// 失败可能是瞬时超时，短缓存避免用户被错误结果困太久。
		ttl = osProxyCacheErrorTTL
	}
	osProxyCache.Lock()
	osProxyCache.entries[key] = osProxyCacheEntry{
		url:     proxyURL,
		err:     err,
		expires: time.Now().Add(ttl),
	}
	// 简单清理过期项，避免 Windows 上按目标 URL 缓存时无限增长。
	if len(osProxyCache.entries) > 64 {
		now = time.Now()
		for k, entry := range osProxyCache.entries {
			if now.After(entry.expires) {
				delete(osProxyCache.entries, k)
			}
		}
	}
	osProxyCache.Unlock()
	return proxyURL, err
}

// DetectSystemProxy 解析目标地址实际会使用的系统代理。
func DetectSystemProxy(ctx context.Context, host string, port int) (ProxyConfig, error) {
	config := ProxyConfig{Mode: ProxyModeSystem, Resolved: true}
	target := proxyTargetURL(host, port)

	req := &http.Request{URL: target}
	proxyURL, err := http.ProxyFromEnvironment(req)
	if err != nil {
		return config, err
	}
	if proxyURL != nil {
		config.URL = proxyURL.String()
		return config, nil
	}

	if raw := firstEnv("ALL_PROXY", "all_proxy"); raw != "" && !matchesNoProxy(host, port, firstEnv("NO_PROXY", "no_proxy")) {
		proxyURL, err = normalizeProxyURL(raw)
		if err != nil {
			return config, err
		}
		config.URL = proxyURL.String()
		return config, nil
	}

	switch runtime.GOOS {
	case "windows":
		proxyURL, err = cachedOSProxy("windows:"+target.String(), func() (*url.URL, error) {
			return detectWindowsSystemProxy(ctx, target)
		})
	case "darwin":
		proxyURL, err = cachedOSProxy("darwin:"+strconv.Itoa(port), func() (*url.URL, error) {
			return detectDarwinSystemProxy(ctx, port)
		})
	default:
		return config, nil
	}
	if err != nil {
		return config, err
	}
	if proxyURL != nil {
		config.URL = proxyURL.String()
	}
	return config, nil
}

// ProxyForURL 返回访问 rawURL 实际会使用的代理配置。
// mode 为 ProxyModeDirect 时直接返回直连配置；否则按 URL 的主机和端口检测系统代理，
// 检测失败时返回直连配置和错误（调用方通常应按直连继续）。
func ProxyForURL(ctx context.Context, rawURL string, mode ProxyMode) (ProxyConfig, error) {
	if mode == ProxyModeDirect {
		return ProxyConfig{Mode: ProxyModeDirect, Resolved: true}, nil
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return ProxyConfig{Mode: ProxyModeSystem, Resolved: true}, err
	}
	host := u.Hostname()
	if host == "" {
		return ProxyConfig{Mode: ProxyModeSystem, Resolved: true}, fmt.Errorf("URL 缺少主机名: %q", rawURL)
	}
	port := 443
	if u.Scheme == "http" {
		port = 80
	}
	if rawPort := u.Port(); rawPort != "" {
		if n, err := strconv.Atoi(rawPort); err == nil {
			port = n
		}
	}
	return DetectSystemProxy(ctx, host, port)
}

// ProxyDisplay 返回适合界面显示且不包含认证信息的代理地址。
func ProxyDisplay(config ProxyConfig) string {
	if config.URL == "" {
		return ""
	}
	u, err := normalizeProxyURL(config.URL)
	if err != nil {
		return config.URL
	}
	u.User = nil
	u.Path = ""
	u.RawPath = ""
	u.RawQuery = ""
	u.Fragment = ""
	return strings.TrimSuffix(u.String(), "/")
}

// DialTCP 根据代理配置建立到 address 的 TCP 连接，并报告是否实际使用了代理。
func DialTCP(ctx context.Context, address string, config ProxyConfig) (stdnet.Conn, bool, error) {
	if config.Mode == ProxyModeDirect {
		conn, err := (&stdnet.Dialer{}).DialContext(ctx, "tcp", address)
		return conn, false, err
	}
	if !config.Resolved {
		host, portText, err := stdnet.SplitHostPort(address)
		if err != nil {
			return nil, false, err
		}
		port, err := strconv.Atoi(portText)
		if err != nil {
			return nil, false, err
		}
		config, err = DetectSystemProxy(ctx, host, port)
		if err != nil {
			// 系统代理无法检测时保持工具可用，按“未检测到代理”直连。
			config = ProxyConfig{Mode: ProxyModeSystem, Resolved: true}
		}
	}
	if config.URL == "" {
		conn, err := (&stdnet.Dialer{}).DialContext(ctx, "tcp", address)
		return conn, false, err
	}

	proxyURL, err := normalizeProxyURL(config.URL)
	if err != nil {
		return nil, true, err
	}
	switch proxyURL.Scheme {
	case "http", "https":
		conn, err := dialHTTPProxy(ctx, proxyURL, address)
		return conn, true, err
	case "socks", "socks5", "socks5h":
		conn, err := dialSOCKS5Proxy(ctx, proxyURL, address)
		return conn, true, err
	default:
		return nil, true, fmt.Errorf("不支持的代理协议: %s", proxyURL.Scheme)
	}
}

// newProxyHTTPClient 构造统一走 DialTCP 的 HTTP 客户端：所有连接（含 HTTPS 的
// CONNECT 隧道）都复用系统代理检测与 HTTP CONNECT / HTTPS CONNECT / SOCKS5 支持。
// dialTimeout 单独限制建连，tlsHandshakeTimeout 限制目标 TLS 握手。
func newProxyHTTPClient(proxy ProxyConfig, dialTimeout, tlsHandshakeTimeout time.Duration) *http.Client {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (stdnet.Conn, error) {
			// 代理隧道建立可能挂住，单独限时；成功后 DialTCP 会清掉连接 deadline。
			dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
			defer cancel()
			conn, _, err := DialTCP(dialCtx, addr, proxy)
			return conn, err
		},
		TLSHandshakeTimeout: tlsHandshakeTimeout,
		// 都是短时一次性请求或大流量顺序读，复用连接没有收益；
		// 关闭 keep-alive 也避免结束后残留空闲连接。
		DisableKeepAlives: true,
	}
	return &http.Client{Transport: transport}
}

func proxyTargetURL(host string, port int) *url.URL {
	scheme := "http"
	if port == 443 {
		scheme = "https"
	}
	return &url.URL{Scheme: scheme, Host: stdnet.JoinHostPort(host, strconv.Itoa(port))}
}

func detectWindowsSystemProxy(parent context.Context, target *url.URL) (*url.URL, error) {
	ctx, cancel := context.WithTimeout(parent, 8*time.Second)
	defer cancel()
	const script = `$ErrorActionPreference = 'Stop'
$target = [Uri]$env:NETMON_PROXY_TARGET
$systemProxy = [System.Net.WebRequest]::GetSystemWebProxy()
if ($systemProxy.IsBypassed($target)) { exit 0 }
$resolved = $systemProxy.GetProxy($target)
if ($resolved -and $resolved.AbsoluteUri -ne $target.AbsoluteUri) {
    Write-Output ('PROXY=' + $resolved.AbsoluteUri)
}`
	cmd := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "NETMON_PROXY_TARGET="+target.String())
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	for _, line := range strings.Split(decodeLocal(out), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "PROXY=") {
			return normalizeProxyURL(strings.TrimSpace(strings.TrimPrefix(line, "PROXY=")))
		}
	}
	return nil, nil
}

func detectDarwinSystemProxy(parent context.Context, port int) (*url.URL, error) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "scutil", "--proxy").Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	values := make(map[string]string)
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok {
			values[strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}

	type candidate struct {
		enable string
		host   string
		port   string
		scheme string
	}
	candidates := []candidate{
		{enable: "HTTPSEnable", host: "HTTPSProxy", port: "HTTPSPort", scheme: "http"},
		{enable: "SOCKSEnable", host: "SOCKSProxy", port: "SOCKSPort", scheme: "socks5"},
		{enable: "HTTPEnable", host: "HTTPProxy", port: "HTTPPort", scheme: "http"},
	}
	if port != 443 {
		candidates[0], candidates[2] = candidates[2], candidates[0]
	}
	for _, item := range candidates {
		if values[item.enable] != "1" || values[item.host] == "" || values[item.port] == "" {
			continue
		}
		return normalizeProxyURL(item.scheme + "://" + stdnet.JoinHostPort(values[item.host], values[item.port]))
	}
	return nil, nil
}

func normalizeProxyURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("无效代理地址 %q: %w", raw, err)
	}
	if u.Hostname() == "" {
		return nil, fmt.Errorf("无效代理地址 %q", raw)
	}
	if u.Scheme == "socks" {
		u.Scheme = "socks5"
	}
	if u.Port() == "" {
		port := "80"
		switch u.Scheme {
		case "https":
			port = "443"
		case "socks5", "socks5h":
			port = "1080"
		}
		u.Host = stdnet.JoinHostPort(u.Hostname(), port)
	}
	return u, nil
}

func dialHTTPProxy(ctx context.Context, proxyURL *url.URL, target string) (stdnet.Conn, error) {
	conn, err := (&stdnet.Dialer{}).DialContext(ctx, "tcp", proxyURL.Host)
	if err != nil {
		return nil, err
	}
	closeOnError := true
	defer func() {
		if closeOnError {
			_ = conn.Close()
		}
	}()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if proxyURL.Scheme == "https" {
		tlsConn := tls.Client(conn, &tls.Config{ServerName: proxyURL.Hostname(), MinVersion: tls.VersionTLS12})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return nil, err
		}
		conn = tlsConn
	}

	req := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Opaque: target},
		Host:   target,
		Header: make(http.Header),
	}
	if proxyURL.User != nil {
		password, _ := proxyURL.User.Password()
		token := base64.StdEncoding.EncodeToString([]byte(proxyURL.User.Username() + ":" + password))
		req.Header.Set("Proxy-Authorization", "Basic "+token)
	}
	if err := req.Write(conn); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("HTTP 代理 CONNECT 返回 %s", resp.Status)
	}
	_ = conn.SetDeadline(time.Time{})
	closeOnError = false
	return &bufferedConn{Conn: conn, reader: reader}, nil
}

func dialSOCKS5Proxy(ctx context.Context, proxyURL *url.URL, target string) (stdnet.Conn, error) {
	conn, err := (&stdnet.Dialer{}).DialContext(ctx, "tcp", proxyURL.Host)
	if err != nil {
		return nil, err
	}
	closeOnError := true
	defer func() {
		if closeOnError {
			_ = conn.Close()
		}
	}()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	methods := []byte{0x00}
	if proxyURL.User != nil {
		methods = append(methods, 0x02)
	}
	greeting := append([]byte{0x05, byte(len(methods))}, methods...)
	if err := writeAll(conn, greeting); err != nil {
		return nil, err
	}
	response := make([]byte, 2)
	if _, err := io.ReadFull(conn, response); err != nil {
		return nil, err
	}
	if response[0] != 0x05 || response[1] == 0xff {
		return nil, fmt.Errorf("SOCKS5 代理不接受认证方式")
	}
	if response[1] == 0x02 {
		if proxyURL.User == nil {
			return nil, fmt.Errorf("SOCKS5 代理要求认证")
		}
		password, _ := proxyURL.User.Password()
		username := proxyURL.User.Username()
		if len(username) > 255 || len(password) > 255 {
			return nil, fmt.Errorf("SOCKS5 代理认证信息过长")
		}
		auth := []byte{0x01, byte(len(username))}
		auth = append(auth, username...)
		auth = append(auth, byte(len(password)))
		auth = append(auth, password...)
		if err := writeAll(conn, auth); err != nil {
			return nil, err
		}
		if _, err := io.ReadFull(conn, response); err != nil {
			return nil, err
		}
		if response[1] != 0x00 {
			return nil, fmt.Errorf("SOCKS5 代理认证失败")
		}
	}

	host, portText, err := stdnet.SplitHostPort(target)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return nil, err
	}
	request := []byte{0x05, 0x01, 0x00}
	if ip := stdnet.ParseIP(host); ip != nil {
		if ipv4 := ip.To4(); ipv4 != nil {
			request = append(request, 0x01)
			request = append(request, ipv4...)
		} else {
			request = append(request, 0x04)
			request = append(request, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return nil, fmt.Errorf("SOCKS5 目标主机名过长")
		}
		request = append(request, 0x03, byte(len(host)))
		request = append(request, host...)
	}
	request = binary.BigEndian.AppendUint16(request, uint16(port))
	if err := writeAll(conn, request); err != nil {
		return nil, err
	}

	header := make([]byte, 4)
	if _, err := io.ReadFull(conn, header); err != nil {
		return nil, err
	}
	if header[0] != 0x05 || header[1] != 0x00 {
		return nil, fmt.Errorf("SOCKS5 CONNECT 失败，代码 %d", header[1])
	}
	var addressBytes int
	switch header[3] {
	case 0x01:
		addressBytes = 4
	case 0x04:
		addressBytes = 16
	case 0x03:
		length := []byte{0}
		if _, err := io.ReadFull(conn, length); err != nil {
			return nil, err
		}
		addressBytes = int(length[0])
	default:
		return nil, fmt.Errorf("SOCKS5 返回未知地址类型 %d", header[3])
	}
	if _, err := io.CopyN(io.Discard, conn, int64(addressBytes+2)); err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	closeOnError = false
	return conn, nil
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		data = data[n:]
	}
	return nil
}

type bufferedConn struct {
	stdnet.Conn
	reader *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.reader.Read(p)
}

func firstEnv(names ...string) string {
	for _, name := range names {
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
	}
	return ""
}

func matchesNoProxy(host string, port int, raw string) bool {
	host = strings.Trim(strings.ToLower(host), "[]")
	ip := stdnet.ParseIP(host)
	for _, entry := range strings.Split(raw, ",") {
		entry = strings.TrimSpace(strings.ToLower(entry))
		if entry == "" {
			continue
		}
		if entry == "*" {
			return true
		}
		if _, network, err := stdnet.ParseCIDR(entry); err == nil && ip != nil && network.Contains(ip) {
			return true
		}
		entryHost := entry
		if parsedHost, parsedPort, err := stdnet.SplitHostPort(entry); err == nil {
			if parsedPort != strconv.Itoa(port) {
				continue
			}
			entryHost = parsedHost
		}
		entryHost = strings.TrimPrefix(strings.Trim(entryHost, "[]"), ".")
		if host == entryHost || strings.HasSuffix(host, "."+entryHost) {
			return true
		}
	}
	return false
}
