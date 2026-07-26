package net

import (
	"net/http"
	"net/http/httptest"
	"testing"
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

	total, rangeOK, err := probe(server.URL)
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
