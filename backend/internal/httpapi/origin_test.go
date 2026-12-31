package httpapi

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestForwardedIdentityRequiresExplicitTrust(t *testing.T) {
	r := httptest.NewRequest("GET", "http://admin.test", nil)
	r.Header.Set("X-Forwarded-For", "invalid, 198.51.100.2")
	r.Header.Set("X-Real-IP", "198.51.100.3")
	r.Header.Set("CF-Connecting-IP", "198.51.100.4")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.RemoteAddr = "127.0.0.1:9000"
	if clientIPFromRequest(r, false) != "127.0.0.1" || isSecureRequest(r, false) {
		t.Fatal("implicit header trust")
	}
	if clientIPFromRequest(r, true) != "198.51.100.4" || !isSecureRequest(r, true) {
		t.Fatal("trusted proxy ignored")
	}
	r.Header.Set("CF-Connecting-IP", "garbage")
	if clientIPFromRequest(r, true) != "127.0.0.1" {
		t.Fatal("invalid header fallback")
	}
	r.RemoteAddr = "203.0.113.10:443"
	r.Header.Set("CF-Connecting-IP", "198.51.100.4")
	if clientIPFromRequest(r, true) != "203.0.113.10" || isSecureRequest(r, true) {
		t.Fatal("external proxy trusted")
	}
	// Empty RemoteAddr WITHOUT a real Unix socket LocalAddrContextKey must NEVER be trusted.
	r.RemoteAddr = ""
	if clientIPFromRequest(r, true) != "" || isSecureRequest(r, true) {
		t.Fatal("empty non-unix RemoteAddr trusted forwarded headers")
	}
}

func TestUnixSocketProxyTrustAndExplicitGate(t *testing.T) {
	// Use /tmp to stay well below macOS 104-byte Unix domain socket path limit.
	dir, err := os.MkdirTemp("/tmp", "ph-uds-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sockPath := filepath.Join(dir, "admin.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()

	type obs struct {
		ipTrusted      string
		secTrusted     bool
		ipUntrusted    string
		secUntrusted   bool
		remoteObserved string
	}
	gotCh := make(chan obs, 1)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotCh <- obs{
				ipTrusted:      clientIPFromRequest(r, true),
				secTrusted:     isSecureRequest(r, true),
				ipUntrusted:    clientIPFromRequest(r, false),
				secUntrusted:   isSecureRequest(r, false),
				remoteObserved: r.RemoteAddr,
			}
			w.WriteHeader(http.StatusOK)
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", sockPath)
			},
		},
	}
	req, err := http.NewRequest(http.MethodGet, "http://admin.test/check", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("CF-Connecting-IP", "198.51.100.77")
	req.Header.Set("X-Forwarded-Proto", "https")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	got := <-gotCh
	if got.ipTrusted != "198.51.100.77" || !got.secTrusted {
		t.Fatalf("unix socket with trustCF=true did not honor forwarded headers: %+v", got)
	}
	if got.ipUntrusted == "198.51.100.77" || got.secUntrusted {
		t.Fatalf("unix socket with trustCF=false must not trust forwarded headers: %+v", got)
	}
}

func TestAdminOriginRequiresConsistentHeaders(t *testing.T) {
	newPost := func() *http.Request {
		r := httptest.NewRequest("POST", "https://admin.test/admin/v1/settings", nil)
		r.Host = "admin.test"
		return r
	}

	r := newPost()
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Origin", "https://admin.test")
	if !verifySameOriginCSRF(r) {
		t.Fatal("same origin rejected")
	}

	r = newPost()
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Set("Origin", "https://elsewhere.test")
	if verifySameOriginCSRF(r) {
		t.Fatal("conflicting origin accepted")
	}

	r = newPost()
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.Header.Set("Origin", "https://admin.test")
	if verifySameOriginCSRF(r) {
		t.Fatal("cross site accepted")
	}

	// Duplicate Origin headers must be rejected even if the first matches Host.
	r = newPost()
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	r.Header.Add("Origin", "https://admin.test")
	r.Header.Add("Origin", "https://evil.test")
	if verifySameOriginCSRF(r) {
		t.Fatal("duplicate Origin headers accepted")
	}

	// Malformed Origin values (path, query, fragment, null, empty) must be rejected.
	for _, bad := range []string{
		"https://admin.test/path",
		"https://admin.test?q=1",
		"https://admin.test#frag",
		"null",
		"",
		"https://user@admin.test",
	} {
		r = newPost()
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Add("Origin", bad)
		if verifySameOriginCSRF(r) {
			t.Fatalf("malformed Origin %q accepted", bad)
		}
	}
}
