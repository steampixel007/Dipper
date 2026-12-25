package core

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/steampixel007/Dipper/internal/proxy"
)

func TestResolveHashReusesHTTPConnectionAndHonorsDynamicProxy(t *testing.T) {
	torrentBytes := []byte("d4:infod4:name4:test12:piece lengthi16384e6:pieces20:01234567890123456789ee")
	var (
		mu          sync.Mutex
		remoteAddrs = map[string]struct{}{}
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		remoteAddrs[r.RemoteAddr] = struct{}{}
		mu.Unlock()
		_, _ = w.Write(torrentBytes)
	}))
	defer server.Close()

	client := newTorrentHTTPClient()
	defer client.CloseIdleConnections()

	res := Resource{TorrentURL: server.URL + "/ep1.torrent"}
	h1, err := resolveHashWithClient(t.Context(), client, res)
	if err != nil {
		t.Fatalf("first resolveHash failed: %v", err)
	}
	h2, err := resolveHashWithClient(t.Context(), client, res)
	if err != nil {
		t.Fatalf("second resolveHash failed: %v", err)
	}
	if h1 != h2 {
		t.Fatalf("hashes differed: %q vs %q", h1, h2)
	}

	mu.Lock()
	connCount := len(remoteAddrs)
	mu.Unlock()
	if connCount != 1 {
		t.Fatalf("resolveHash opened %d TCP connections for 2 sequential fetches, want 1 reused connection", connCount)
	}

	// Verify the shared transport resolves dynamic proxy changes without rebuilding the client.
	transport, ok := client.Transport.(*http.Transport)
	if !ok || transport.Proxy == nil {
		t.Fatalf("transport = %T, want *http.Transport with proxy.Func", client.Transport)
	}
	t.Cleanup(func() { proxy.Configure(proxy.ModeAuto, "") })
	req, err := http.NewRequest(http.MethodGet, "https://mikanani.me/Download/test.torrent", nil)
	if err != nil {
		t.Fatal(err)
	}
	proxy.Configure(proxy.ModeCustom, "http://192.0.2.10:7897")
	got, err := transport.Proxy(req)
	if err != nil || got == nil || got.String() != "http://192.0.2.10:7897" {
		t.Fatalf("custom proxy = %v, %v; want http://192.0.2.10:7897", got, err)
	}
	proxy.Configure(proxy.ModeDirect, "")
	got, err = transport.Proxy(req)
	if err != nil || got != nil {
		t.Fatalf("direct proxy = %v, %v; want nil", got, err)
	}
}
