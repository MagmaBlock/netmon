package net

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v0.5.0", "v0.5.0", 0},
		{"v0.6.0", "v0.5.0", 1},
		{"v0.5.1", "v0.5.0", 1},
		{"v0.10.0", "v0.9.9", 1},
		{"v1.0.0", "v0.99.99", 1},
		{"0.5.0", "v0.5.0", 0},
		{"V0.5.0", "v0.5.0", 0},
		{"v0.6.0-rc.1", "v0.6.0", -1},
		{"v0.6.0", "v0.6.0-rc.1", 1},
		{"v0.6.0-rc.2", "v0.6.0-rc.1", 1},
		{"v0.6.0-rc.10", "v0.6.0-rc.2", 1},
		{"v0.6.0-alpha", "v0.6.0-alpha.1", -1},
		{"v0.6.0-alpha.1", "v0.6.0-alpha.beta", -1},
		{"v0.6.0+meta", "v0.6.0", 0},
	}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestIsReleaseVersion(t *testing.T) {
	for _, v := range []string{"v0.5.0", "0.5.0", "V1.2.3-rc.1"} {
		if !IsReleaseVersion(v) {
			t.Errorf("IsReleaseVersion(%q) = false, want true", v)
		}
	}
	for _, v := range []string{"", "dev", "main", "v", "v1.x.0", "v1..0", "v1.0.0-"} {
		if IsReleaseVersion(v) {
			t.Errorf("IsReleaseVersion(%q) = true, want false", v)
		}
	}
}

func TestCheckUpdateSkipsDev(t *testing.T) {
	info, err := CheckUpdate(context.Background(), "dev")
	if err != nil || info != nil {
		t.Fatalf("CheckUpdate(dev) = (%+v, %v), want (nil, nil)", info, err)
	}
}

func TestFetchLatestRelease(t *testing.T) {
	var gotUA, gotAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA = r.Header.Get("User-Agent")
		gotAccept = r.Header.Get("Accept")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"tag_name": "v0.6.0",
			"html_url": "https://github.com/MagmaBlock/netmon/releases/tag/v0.6.0",
		})
	}))
	defer srv.Close()

	info, err := fetchLatestRelease(context.Background(), srv.Client(), srv.URL, "v0.5.0")
	if err != nil {
		t.Fatal(err)
	}
	if info == nil {
		t.Fatal("expected update info, got nil")
	}
	if info.Latest != "v0.6.0" || info.Current != "v0.5.0" {
		t.Errorf("unexpected version info: %+v", info)
	}
	if info.URL != "https://github.com/MagmaBlock/netmon/releases/tag/v0.6.0" {
		t.Errorf("unexpected URL: %q", info.URL)
	}
	if gotUA == "" {
		t.Error("User-Agent header is required by GitHub API")
	}
	if !strings.Contains(gotAccept, "github+json") {
		t.Errorf("unexpected Accept header: %q", gotAccept)
	}
}

func TestFetchLatestReleaseNoUpdate(t *testing.T) {
	for _, tag := range []string{"v0.5.0", "v0.4.9"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]string{"tag_name": tag})
		}))
		info, err := fetchLatestRelease(context.Background(), srv.Client(), srv.URL, "v0.5.0")
		srv.Close()
		if err != nil || info != nil {
			t.Errorf("tag %s: got (%+v, %v), want (nil, nil)", tag, info, err)
		}
	}
}

func TestFetchLatestReleaseUntrustedURLFallsBack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"tag_name": "v0.6.0",
			"html_url": "https://evil.example/release",
		})
	}))
	defer srv.Close()

	info, err := fetchLatestRelease(context.Background(), srv.Client(), srv.URL, "v0.5.0")
	if err != nil {
		t.Fatal(err)
	}
	want := "https://github.com/MagmaBlock/netmon/releases/tag/v0.6.0"
	if info == nil || info.URL != want {
		t.Fatalf("got %+v, want URL %q", info, want)
	}
}

func TestFetchLatestReleaseErrors(t *testing.T) {
	t.Run("not found", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()
		info, err := fetchLatestRelease(context.Background(), srv.Client(), srv.URL, "v0.5.0")
		if err != nil || info != nil {
			t.Fatalf("got (%+v, %v), want (nil, nil)", info, err)
		}
	})
	t.Run("bad status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "rate limited", http.StatusForbidden)
		}))
		defer srv.Close()
		if _, err := fetchLatestRelease(context.Background(), srv.Client(), srv.URL, "v0.5.0"); err == nil {
			t.Fatal("expected error for non-200 response")
		}
	})
	t.Run("invalid tag", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]string{"tag_name": "nightly"})
		}))
		defer srv.Close()
		if _, err := fetchLatestRelease(context.Background(), srv.Client(), srv.URL, "v0.5.0"); err == nil {
			t.Fatal("expected error for invalid release tag")
		}
	})
}
