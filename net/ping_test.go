package net

import (
	"context"
	stdnet "net"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestPingCommandAddressFamily(t *testing.T) {
	const host = "example.com"
	tests := []struct {
		name     string
		goos     string
		family   IPFamily
		wantName string
		wantArgs []string
	}{
		{name: "windows auto", goos: "windows", family: IPFamilyAuto, wantName: "ping", wantArgs: []string{"-t", host}},
		{name: "windows IPv4", goos: "windows", family: IPFamilyV4, wantName: "ping", wantArgs: []string{"-t", "-4", host}},
		{name: "windows IPv6", goos: "windows", family: IPFamilyV6, wantName: "ping", wantArgs: []string{"-t", "-6", host}},
		{name: "linux auto", goos: "linux", family: IPFamilyAuto, wantName: "ping", wantArgs: []string{host}},
		{name: "linux IPv4", goos: "linux", family: IPFamilyV4, wantName: "ping", wantArgs: []string{"-4", host}},
		{name: "linux IPv6", goos: "linux", family: IPFamilyV6, wantName: "ping", wantArgs: []string{"-6", host}},
		{name: "macOS auto", goos: "darwin", family: IPFamilyAuto, wantName: "ping", wantArgs: []string{host}},
		{name: "macOS IPv4", goos: "darwin", family: IPFamilyV4, wantName: "ping", wantArgs: []string{host}},
		{name: "macOS IPv6", goos: "darwin", family: IPFamilyV6, wantName: "ping6", wantArgs: []string{host}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			name, args := pingCommandForOS(tt.goos, host, tt.family)
			if name != tt.wantName || !slices.Equal(args, tt.wantArgs) {
				t.Fatalf("ping command = %q %v, want %q %v", name, args, tt.wantName, tt.wantArgs)
			}
		})
	}
}

func TestVerifyProxyTargetCompletesTLSHandshake(t *testing.T) {
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()

	conn, err := stdnet.Dial("tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := verifyProxyTarget(ctx, conn, "example.com"); err != nil {
		t.Fatalf("proxy target TLS handshake failed: %v", err)
	}
}
