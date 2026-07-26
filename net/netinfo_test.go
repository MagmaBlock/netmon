package net

import (
	"net/http"
	"testing"
)

func TestParseSelfPubAndGeo(t *testing.T) {
	body := []byte(`{
		"ip": "151.242.36.17",
		"city": "Ebara",
		"region": "Tokyo",
		"country": "JP",
		"org": "AS401243 Komi LLC"
	}`)
	got := parseSelfPubAndGeo(body)
	if !got.OK || got.IP != "151.242.36.17" {
		t.Fatalf("parsed proxy public IP = %+v", got)
	}
	wantGeo := "Ebara / Tokyo / JP  [AS401243 Komi LLC]"
	if got.Geo != wantGeo {
		t.Fatalf("parsed proxy geo = %q, want %q", got.Geo, wantGeo)
	}
}

func TestParseSelfPubAndGeoRejectsInvalidIP(t *testing.T) {
	for _, body := range [][]byte{
		[]byte(`{"ip":"not-an-ip","city":"Tokyo"}`),
		[]byte(`{"city":"Tokyo"}`),
		[]byte(`not-json`),
	} {
		if got := parseSelfPubAndGeo(body); got.OK {
			t.Fatalf("invalid ipinfo response was accepted: %s", body)
		}
	}
}

func TestNewInfoHTTPClientSeparatesDirectAndProxy(t *testing.T) {
	direct, err := newInfoHTTPClient("")
	if err != nil {
		t.Fatal(err)
	}
	directTransport := direct.Transport.(*http.Transport)
	if directTransport.Proxy != nil {
		t.Fatal("direct public IP client inherited a proxy")
	}

	proxied, err := newInfoHTTPClient("http://127.0.0.1:7890")
	if err != nil {
		t.Fatal(err)
	}
	proxyTransport := proxied.Transport.(*http.Transport)
	req, _ := http.NewRequest(http.MethodGet, "https://ipinfo.io/json", nil)
	proxyURL, err := proxyTransport.Proxy(req)
	if err != nil {
		t.Fatal(err)
	}
	if proxyURL == nil || proxyURL.String() != "http://127.0.0.1:7890" {
		t.Fatalf("proxy public IP client resolved proxy %v", proxyURL)
	}
}
