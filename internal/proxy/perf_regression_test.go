package proxy

import (
	"net/http"
	"net/url"
	"testing"
)

func TestForSettingsAvoidsReparsingProxyURL(t *testing.T) {
	proxyFn := ForSettings(ModeCustom, "http://127.0.0.1:7890")
	req := &http.Request{URL: &url.URL{Scheme: "https", Host: "mikanani.me"}}

	got, err := proxyFn(req)
	if err != nil || got == nil || got.Host != "127.0.0.1:7890" {
		t.Fatalf("proxyFn = %v, %v; want http://127.0.0.1:7890", got, err)
	}
	allocs := testing.AllocsPerRun(100, func() {
		u, err := proxyFn(req)
		if err != nil || u == nil || u.Host != "127.0.0.1:7890" {
			t.Fatalf("proxyFn = %v, %v", u, err)
		}
	})
	if allocs > 1 {
		t.Fatalf("ForSettings proxy func allocated %.1f times per request, want <= 1", allocs)
	}
}

func TestLoopbackZeroAlloc(t *testing.T) {
	if !loopback("127.0.0.1") || !loopback("::1") || !loopback("localhost") || !loopback("sub.localhost") {
		t.Fatal("loopback missed local address")
	}
	if loopback("mikanani.me") || loopback("8.8.8.8") {
		t.Fatal("loopback falsely matched remote address")
	}
	allocs := testing.AllocsPerRun(100, func() {
		if !loopback("127.0.0.1") || loopback("mikanani.me") {
			t.Fatal("unexpected loopback result")
		}
	})
	if allocs > 0 {
		t.Fatalf("loopback allocated %.1f times, want 0", allocs)
	}
}
