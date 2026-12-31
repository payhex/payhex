package httpapi

import (
	"context"
	"encoding/json"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/danielgtaylor/huma/v2"
	"github.com/hashicorp/golang-lru/v2/simplelru"
	"github.com/payhex/payhex/backend/internal/gateway"
	"github.com/payhex/payhex/backend/internal/kit"
	"golang.org/x/time/rate"
)

// Dependencies wires the unified gateway service into the dual-port HTTP routers (zero internal/store import!).
type Dependencies struct {
	Cfg        kit.Config
	Gateway    *gateway.Service
	PingDB     func(context.Context) error
	CheckoutFS fs.FS
	AdminFS    fs.FS
}

func mapErr(err error) error {
	if err == nil {
		return nil
	}
	if ae, ok := kit.AsAppError(err); ok {
		if len(ae.Details) > 0 {
			errs := make([]error, 0, len(ae.Details))
			for _, d := range ae.Details {
				errs = append(errs, &huma.ErrorDetail{
					Location: d.Location,
					Message:  d.Message,
					Value:    d.Value,
				})
			}
			return huma.NewError(ae.Status, ae.Message, errs...)
		}
		return huma.NewError(ae.Status, ae.Message, err)
	}
	return huma.Error500InternalServerError("Internal server error")
}

func isTrustedProxyPeer(r *http.Request) bool {
	if local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok && local != nil {
		switch local.Network() {
		case "unix", "unixpacket":
			return true
		}
	}
	host := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(host); err == nil && h != "" {
		host = h
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
}

// clientIPFromRequest extracts the real client IP without trusting spoofed forwarding headers from untrusted peers.
func clientIPFromRequest(r *http.Request, trustCF bool) string {
	remoteHost := strings.TrimSpace(r.RemoteAddr)
	if h, _, err := net.SplitHostPort(remoteHost); err == nil && h != "" {
		remoteHost = h
	}
	if trustCF && isTrustedProxyPeer(r) {
		if ip, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); err == nil && ip.Zone() == "" {
			return ip.Unmap().String()
		}
	}
	return remoteHost
}

func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{
		"code":    code,
		"message": message,
	})
}

var originProtection = http.NewCrossOriginProtection()

func verifySameOriginCSRF(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	if originProtection.Check(r) != nil {
		return false
	}
	// Reject duplicate Origin headers, malformed Origin values, and Origin/Host conflicts
	// even when Sec-Fetch-Site claims same-origin.
	origins := r.Header.Values("Origin")
	if len(origins) > 1 {
		return false
	}
	if len(origins) == 1 {
		origin := strings.TrimSpace(origins[0])
		if origin == "" {
			return false
		}
		u, err := url.Parse(origin)
		if err != nil ||
			(u.Scheme != "https" && u.Scheme != "http") ||
			u.User != nil ||
			u.Host == "" ||
			u.Path != "" ||
			u.RawQuery != "" ||
			u.Fragment != "" ||
			!strings.EqualFold(u.Host, r.Host) {
			return false
		}
	}
	return true
}

func extractAPIKey(authHeader string) string {
	h := strings.TrimSpace(authHeader)
	if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

type ipRateLimiter struct {
	mu    sync.Mutex
	cache *simplelru.LRU[string, *rate.Limiter]
	rps   rate.Limit
	burst int
}

func newIPRateLimiter(rpm int, burst int) *ipRateLimiter {
	c, _ := simplelru.NewLRU[string, *rate.Limiter](4096, nil)
	return &ipRateLimiter{
		cache: c,
		rps:   rate.Limit(rpm) / 60.0,
		burst: burst,
	}
}

func (l *ipRateLimiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	lim, ok := l.cache.Get(key)
	if !ok {
		lim = rate.NewLimiter(l.rps, l.burst)
		l.cache.Add(key, lim)
	}
	return lim.Allow()
}

func rateLimitMiddleware(lim *ipRateLimiter, trustCF bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !lim.allow(clientIPFromRequest(r, trustCF)) {
			w.Header().Set("Retry-After", "10")
			http.Error(w, `{"code":"rate_limited","message":"Too many requests"}`, http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isSecureRequest(r *http.Request, trustCF bool) bool {
	if r.TLS != nil {
		return true
	}
	if trustCF && isTrustedProxyPeer(r) {
		return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
	}
	return false
}

func securityHeaders(allowIframe bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !allowIframe {
			w.Header().Set("X-Frame-Options", "DENY")
		}
		next.ServeHTTP(w, r)
	})
}

func serveSPA(staticFS fs.FS) http.Handler {
	if staticFS == nil {
		return http.NotFoundHandler()
	}
	fileSrv := http.FileServer(http.FS(staticFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/admin/v1/") || strings.HasPrefix(r.URL.Path, "/v1/") || strings.HasPrefix(r.URL.Path, "/public/v1/") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"not_found","message":"Endpoint not found"}`))
			return
		}
		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" {
			clean = "index.html"
		}
		if f, err := staticFS.Open(clean); err == nil {
			_ = f.Close()
			fileSrv.ServeHTTP(w, r)
			return
		}
		indexBytes, err := fs.ReadFile(staticFS, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(indexBytes)
	})
}

// cfAccessVerifier lazily validates Cloudflare Access OIDC JWTs on the admin listener (:8090 / unix://).
type cfAccessVerifier struct {
	mu       sync.Mutex
	verifier *oidc.IDTokenVerifier
	teamDom  string
	aud      string
	allowed  map[string]bool
}

func newCFAccessVerifier(cfg kit.Config) *cfAccessVerifier {
	allowed := make(map[string]bool)
	for _, e := range cfg.AllowedAdminEmailList() {
		allowed[e] = true
	}
	return &cfAccessVerifier{
		teamDom: strings.TrimRight(strings.TrimSpace(cfg.CFAccessTeamDomain), "/"),
		aud:     strings.TrimSpace(cfg.CFAccessAUD),
		allowed: allowed,
	}
}

func (v *cfAccessVerifier) verify(ctx context.Context, jwtToken string) (string, bool) {
	if strings.TrimSpace(jwtToken) == "" || v.teamDom == "" || v.aud == "" {
		return "", false
	}
	v.mu.Lock()
	ver := v.verifier
	if ver == nil {
		issuer := "https://" + strings.TrimPrefix(strings.TrimPrefix(v.teamDom, "https://"), "http://")
		initCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		provider, err := oidc.NewProvider(initCtx, issuer)
		cancel()
		if err == nil {
			ver = provider.Verifier(&oidc.Config{ClientID: v.aud})
			v.verifier = ver
		}
	}
	v.mu.Unlock()
	if ver == nil {
		return "", false
	}
	tok, err := ver.Verify(ctx, jwtToken)
	if err != nil {
		return "", false
	}
	var claims struct {
		Email string `json:"email"`
	}
	if err := tok.Claims(&claims); err != nil {
		return "", false
	}
	email := strings.ToLower(strings.TrimSpace(claims.Email))
	if email == "" || (len(v.allowed) > 0 && !v.allowed[email]) {
		return "", false
	}
	return email, true
}
