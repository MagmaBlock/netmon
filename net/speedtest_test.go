package net

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	stdnet "net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func directClient() *http.Client {
	return newSpeedClient(ProxyConfig{Mode: ProxyModeDirect, Resolved: true})
}

func TestProbeHandlesCDNIgnoringSingleByteRange(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Range") {
		case "bytes=0-0":
			// 模拟部分 CDN 的特殊行为：忽略单字节 Range，返回整个文件。
			w.Header().Set("Content-Length", "4")
			_, _ = w.Write([]byte("data"))
		case "bytes=0-1":
			w.Header().Set("Content-Range", "bytes 0-1/4")
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write([]byte("da"))
		default:
			http.Error(w, "unexpected range", http.StatusBadRequest)
		}
	}))
	defer server.Close()

	total, rangeOK, err := probe(context.Background(), directClient(), server.URL, "")
	if err != nil {
		t.Fatalf("probe returned error: %v", err)
	}
	if !rangeOK {
		t.Fatal("probe did not detect range support")
	}
	if total != 4 {
		t.Fatalf("probe total = %d, want 4", total)
	}
}

// probe 必须在 ctx 取消后立刻放弃，否则用户取消测速时要干等 30s 超时。
func TestProbeHonorsContextCancellation(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	defer close(release)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	type result struct{ err error }
	done := make(chan result, 1)
	go func() {
		_, _, err := probe(ctx, directClient(), server.URL, "")
		done <- result{err}
	}()

	select {
	case got := <-done:
		// 必须是 ctx 取消本身，而不是等了 30s 的 client Timeout
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("probe error = %v, want context.Canceled", got.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("probe did not abort on a canceled context")
	}
}

func TestResolveURL(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte(`{"url": "https://cdn.example.com/a.zip"}`))
		case "/relative":
			_, _ = w.Write([]byte(`{"url": "/client/a.zip"}`))
		case "/missing":
			_, _ = w.Write([]byte(`{"other": "x"}`))
		case "/notjson":
			_, _ = w.Write([]byte(`<html>landing page</html>`))
		default:
			http.Error(w, "nope", http.StatusInternalServerError)
		}
	}))
	defer server.Close()

	got, err := resolveURL(context.Background(), directClient(), server.URL+"/ok", "url", "")
	if err != nil {
		t.Fatalf("resolveURL returned error: %v", err)
	}
	if got != "https://cdn.example.com/a.zip" {
		t.Fatalf("resolveURL = %q, want the absolute url from the JSON body", got)
	}

	// 相对地址、字段缺失、非 JSON、HTTP 错误都必须在解析阶段报错，
	// 不能留到 probe 阶段变成误导性的 HTTP 状态错误。
	for _, path := range []string{"/relative", "/missing", "/notjson", "/error"} {
		if _, err := resolveURL(context.Background(), directClient(), server.URL+path, "url", ""); err == nil {
			t.Errorf("resolveURL(%s) returned no error", path)
		}
	}
}

// TestSpeedtestViaHTTPConnectProxy 验证测速的探测和分块下载都经过显式代理，
// 且进度里报告实际使用的代理地址。
func TestSpeedtestViaHTTPConnectProxy(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 64<<10)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from, to := int64(0), int64(len(data)-1)
		if raw := r.Header.Get("Range"); raw != "" {
			if _, err := fmt.Sscanf(raw, "bytes=%d-%d", &from, &to); err != nil {
				http.Error(w, "bad range", http.StatusBadRequest)
				return
			}
			if to >= int64(len(data)) {
				to = int64(len(data)) - 1
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", from, to, len(data)))
			w.Header().Set("Content-Length", fmt.Sprintf("%d", to-from+1))
			w.WriteHeader(http.StatusPartialContent)
		}
		_, _ = w.Write(data[from : to+1])
	}))
	defer origin.Close()

	proxyListener, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxyListener.Close()

	connects := make(chan string, 32)
	go func() {
		for {
			conn, err := proxyListener.Accept()
			if err != nil {
				return
			}
			go serveConnectProxyConn(conn, connects)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ch := make(chan Progress, 128)
	go Speedtest(ctx, Target{URL: origin.URL + "/file.bin"}, 20, 4,
		ProxyConfig{Mode: ProxyModeSystem, URL: "http://" + proxyListener.Addr().String(), Resolved: true}, ch)

	var last Progress
	for p := range ch {
		last = p
	}
	if last.Err != nil {
		t.Fatalf("speedtest via proxy failed: %v", last.Err)
	}
	if last.Current != int64(len(data)) {
		t.Fatalf("downloaded %d bytes, want %d", last.Current, len(data))
	}
	if last.Proxy == "" || last.Proxy == "直连" {
		t.Fatalf("progress proxy = %q, want the explicit proxy", last.Proxy)
	}
	if !strings.Contains(last.Proxy, proxyListener.Addr().String()) {
		t.Fatalf("progress proxy = %q, want %q", last.Proxy, proxyListener.Addr())
	}
	select {
	case target := <-connects:
		if want := strings.TrimPrefix(origin.URL, "http://"); target != want {
			t.Fatalf("CONNECT target = %q, want %q", target, want)
		}
	default:
		t.Fatal("proxy did not receive a CONNECT request")
	}
}

func serveConnectProxyConn(conn stdnet.Conn, connects chan<- string) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	req, err := http.ReadRequest(reader)
	if err != nil {
		return
	}
	if req.Method != http.MethodConnect {
		_, _ = io.WriteString(conn, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
		return
	}
	connects <- req.Host
	upstream, err := stdnet.Dial("tcp", req.Host)
	if err != nil {
		_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	defer upstream.Close()
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	go func() {
		_, _ = io.Copy(upstream, reader)
	}()
	_, _ = io.Copy(conn, upstream)
}

// 部分 CDN（如 Cloudflare 测速接口）对 Range 请求返回 403，
// Vultr 的测速节点在部分网络下返回 503，但普通 GET 都正常；
// 探测应回退并让调用方降级为单线程。
// 同时验证 Referer 会带到回退请求上。
func TestProbeFallsBackWhenRangeRejected(t *testing.T) {
	const referer = "https://speed.cloudflare.com/"
	for _, status := range []int{http.StatusForbidden, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Referer") != referer {
					http.Error(w, "missing referer", http.StatusForbidden)
					return
				}
				if r.Header.Get("Range") != "" {
					http.Error(w, "range not allowed", status)
					return
				}
				w.Header().Set("Content-Length", "8")
				_, _ = w.Write([]byte("12345678"))
			}))
			defer server.Close()

			total, rangeOK, err := probe(context.Background(), directClient(), server.URL, referer)
			if err != nil {
				t.Fatalf("probe fallback returned error: %v", err)
			}
			if rangeOK {
				t.Fatal("probe fallback reported range support")
			}
			if total != 8 {
				t.Fatalf("probe fallback total = %d, want 8", total)
			}
		})
	}
}

// 验证探测回退到普通 GET 后，单线程下载仍然带着 Referer，
// 对应 Cloudflare 这类拒绝 Range、但校验来源页的 CDN。
func TestSpeedtestFallbackSingleThreadWithReferer(t *testing.T) {
	const referer = "https://speed.cloudflare.com/"
	data := bytes.Repeat([]byte("z"), 32<<10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Referer") != referer {
			http.Error(w, "missing referer", http.StatusForbidden)
			return
		}
		if r.Header.Get("Range") != "" {
			http.Error(w, "range not allowed", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
		_, _ = w.Write(data)
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ch := make(chan Progress, 64)
	go Speedtest(ctx, Target{URL: server.URL, Referer: referer}, 20, 4,
		ProxyConfig{Mode: ProxyModeDirect, Resolved: true}, ch)

	var last Progress
	for p := range ch {
		last = p
	}
	if last.Err != nil {
		t.Fatalf("speedtest fallback failed: %v", last.Err)
	}
	if last.Workers != 1 {
		t.Fatalf("speedtest fallback workers = %d, want 1", last.Workers)
	}
	if last.Current != int64(len(data)) {
		t.Fatalf("downloaded %d bytes, want %d", last.Current, len(data))
	}
	if last.Proxy != "直连" {
		t.Fatalf("progress proxy = %q, want 直连", last.Proxy)
	}
}

// Vultr 的测速节点在部分网络下对 Range 请求返回 503（普通 GET 正常），
// 对应 Windows + Clash 环境。此时应回退为单线程完整下载而不是直接失败。
func TestSpeedtestFallbackSingleThreadWhenRangeReturns503(t *testing.T) {
	data := bytes.Repeat([]byte("v"), 32<<10)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			http.Error(w, "range not allowed", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
		_, _ = w.Write(data)
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ch := make(chan Progress, 64)
	go Speedtest(ctx, Target{URL: server.URL}, 20, 4,
		ProxyConfig{Mode: ProxyModeDirect, Resolved: true}, ch)

	var last Progress
	for p := range ch {
		last = p
	}
	if last.Err != nil {
		t.Fatalf("speedtest fallback failed: %v", last.Err)
	}
	if last.Workers != 1 {
		t.Fatalf("speedtest fallback workers = %d, want 1", last.Workers)
	}
	if last.Current != int64(len(data)) {
		t.Fatalf("downloaded %d bytes, want %d", last.Current, len(data))
	}
}

// 平均速度/下载时间应从首个下载字节起算，建连和探测耗时单独计入 ConnectTime。
func TestSpeedtestMeasuresFromFirstDownloadByte(t *testing.T) {
	data := bytes.Repeat([]byte("q"), 32<<10)
	const bodyDelay = 300 * time.Millisecond
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "" {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-1/%d", len(data)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(data[:2])
			return
		}
		time.Sleep(bodyDelay)
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
		_, _ = w.Write(data)
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ch := make(chan Progress, 64)
	go Speedtest(ctx, Target{URL: server.URL}, 10, 1,
		ProxyConfig{Mode: ProxyModeDirect, Resolved: true}, ch)

	var last Progress
	for p := range ch {
		last = p
	}
	if last.Err != nil {
		t.Fatalf("speedtest failed: %v", last.Err)
	}
	if last.Current != int64(len(data)) {
		t.Fatalf("downloaded %d bytes, want %d", last.Current, len(data))
	}
	if last.DownloadStart.IsZero() || !last.DownloadStart.After(last.Start) {
		t.Fatalf("download start = %v, overall start = %v", last.DownloadStart, last.Start)
	}
	if got := last.ConnectTime(); got < bodyDelay {
		t.Fatalf("connect time = %v, want >= %v", got, bodyDelay)
	}
	if elapsed := last.Elapsed(); elapsed >= bodyDelay {
		t.Fatalf("download elapsed = %v, should exclude the %v pre-body delay", elapsed, bodyDelay)
	}
}
