package net

import (
	"bufio"
	"context"
	"fmt"
	"io"
	stdnet "net"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestDialTCPDirect(t *testing.T) {
	listener, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	accepted := make(chan struct{})
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			_ = conn.Close()
			close(accepted)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, usedProxy, err := DialTCP(ctx, listener.Addr().String(), ProxyConfig{Mode: ProxyModeDirect, Resolved: true})
	if err != nil {
		t.Fatalf("direct dial failed: %v", err)
	}
	_ = conn.Close()
	if usedProxy {
		t.Fatal("direct dial reported proxy usage")
	}
	select {
	case <-accepted:
	case <-ctx.Done():
		t.Fatal("direct listener did not accept connection")
	}
}

func TestDialTCPViaHTTPConnectProxy(t *testing.T) {
	listener, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	targets := make(chan string, 1)
	serverErrors := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErrors <- err
			return
		}
		defer conn.Close()
		req, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil {
			serverErrors <- err
			return
		}
		if req.Method != http.MethodConnect {
			serverErrors <- fmt.Errorf("method = %s", req.Method)
			return
		}
		targets <- req.Host
		_, err = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
		serverErrors <- err
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	config := ProxyConfig{Mode: ProxyModeSystem, URL: "http://" + listener.Addr().String(), Resolved: true}
	conn, usedProxy, err := DialTCP(ctx, "example.com:443", config)
	if err != nil {
		t.Fatalf("HTTP proxy dial failed: %v", err)
	}
	_ = conn.Close()
	if !usedProxy {
		t.Fatal("HTTP proxy dial reported direct connection")
	}
	if target := <-targets; target != "example.com:443" {
		t.Fatalf("CONNECT target = %q", target)
	}
	if err := <-serverErrors; err != nil {
		t.Fatalf("HTTP proxy server failed: %v", err)
	}
}

func TestDialTCPViaSOCKS5Proxy(t *testing.T) {
	listener, err := stdnet.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	targets := make(chan string, 1)
	serverErrors := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			serverErrors <- err
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		header := make([]byte, 2)
		if _, err := io.ReadFull(reader, header); err != nil {
			serverErrors <- err
			return
		}
		methods := make([]byte, int(header[1]))
		if _, err := io.ReadFull(reader, methods); err != nil {
			serverErrors <- err
			return
		}
		if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
			serverErrors <- err
			return
		}
		requestHeader := make([]byte, 4)
		if _, err := io.ReadFull(reader, requestHeader); err != nil {
			serverErrors <- err
			return
		}
		if requestHeader[0] != 0x05 || requestHeader[1] != 0x01 || requestHeader[3] != 0x03 {
			serverErrors <- fmt.Errorf("unexpected SOCKS5 request header: %v", requestHeader)
			return
		}
		length, err := reader.ReadByte()
		if err != nil {
			serverErrors <- err
			return
		}
		host := make([]byte, int(length))
		if _, err := io.ReadFull(reader, host); err != nil {
			serverErrors <- err
			return
		}
		port := make([]byte, 2)
		if _, err := io.ReadFull(reader, port); err != nil {
			serverErrors <- err
			return
		}
		targets <- string(host)
		_, err = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, 0, 0})
		serverErrors <- err
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	config := ProxyConfig{Mode: ProxyModeSystem, URL: "socks5://" + listener.Addr().String(), Resolved: true}
	conn, usedProxy, err := DialTCP(ctx, "example.com:443", config)
	if err != nil {
		t.Fatalf("SOCKS5 proxy dial failed: %v", err)
	}
	_ = conn.Close()
	if !usedProxy {
		t.Fatal("SOCKS5 proxy dial reported direct connection")
	}
	if target := <-targets; target != "example.com" {
		t.Fatalf("SOCKS5 target = %q", target)
	}
	if err := <-serverErrors; err != nil {
		t.Fatalf("SOCKS5 proxy server failed: %v", err)
	}
}

func TestProxyDisplayRemovesCredentials(t *testing.T) {
	display := ProxyDisplay(ProxyConfig{URL: "http://user:secret@127.0.0.1:7890/path"})
	if display != "http://127.0.0.1:7890" || strings.Contains(display, "secret") {
		t.Fatalf("proxy display leaked credentials: %q", display)
	}
}

func TestProxyForURLDirectSkipsDetection(t *testing.T) {
	config, err := ProxyForURL(context.Background(), "https://example.com:8443/a.zip", ProxyModeDirect)
	if err != nil {
		t.Fatalf("ProxyForURL direct returned error: %v", err)
	}
	if config.Mode != ProxyModeDirect || !config.Resolved || config.URL != "" {
		t.Fatalf("ProxyForURL direct config = %+v", config)
	}
}

func TestProxyForURLRejectsInvalidURL(t *testing.T) {
	if _, err := ProxyForURL(context.Background(), "://bad", ProxyModeSystem); err == nil {
		t.Fatal("ProxyForURL accepted an invalid URL")
	}
}

func TestCachedOSProxyReusesResult(t *testing.T) {
	calls := 0
	detect := func() (*url.URL, error) {
		calls++
		return url.Parse("http://127.0.0.1:7890")
	}
	key := "test:" + t.Name()

	first, err := cachedOSProxy(key, detect)
	if err != nil || first == nil || first.String() != "http://127.0.0.1:7890" {
		t.Fatalf("first cachedOSProxy = %v, %v", first, err)
	}
	second, err := cachedOSProxy(key, detect)
	if err != nil || second == nil || second.String() != first.String() {
		t.Fatalf("second cachedOSProxy = %v, %v", second, err)
	}
	if calls != 1 {
		t.Fatalf("detect called %d times, want 1 (cache hit expected)", calls)
	}
}

func TestCachedOSProxyCachesFailure(t *testing.T) {
	calls := 0
	detect := func() (*url.URL, error) {
		calls++
		return nil, fmt.Errorf("detect failed")
	}
	key := "test:" + t.Name()

	for i := 0; i < 2; i++ {
		if _, err := cachedOSProxy(key, detect); err == nil {
			t.Fatal("cachedOSProxy returned no error")
		}
	}
	if calls != 1 {
		t.Fatalf("detect called %d times, want 1 (cached failure expected)", calls)
	}
}
