package net

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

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

	total, rangeOK, err := probe(context.Background(), server.URL)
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
		_, _, err := probe(ctx, server.URL)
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

	got, err := resolveURL(context.Background(), server.URL+"/ok", "url")
	if err != nil {
		t.Fatalf("resolveURL returned error: %v", err)
	}
	if got != "https://cdn.example.com/a.zip" {
		t.Fatalf("resolveURL = %q, want the absolute url from the JSON body", got)
	}

	// 相对地址、字段缺失、非 JSON、HTTP 错误都必须在解析阶段报错，
	// 不能留到 probe 阶段变成误导性的 HTTP 状态错误。
	for _, path := range []string{"/relative", "/missing", "/notjson", "/error"} {
		if _, err := resolveURL(context.Background(), server.URL+path, "url"); err == nil {
			t.Errorf("resolveURL(%s) returned no error", path)
		}
	}
}
