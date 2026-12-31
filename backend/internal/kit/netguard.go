package kit

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"code.dny.dev/ssrf"
)

// NewSafeHTTPClient returns an HTTP client hardened against SSRF (blocks RFC1918/loopback/link-local)
// unless allowPrivate is explicitly enabled (for local dev/testing).
func NewSafeHTTPClient(timeout time.Duration, allowPrivate bool) *http.Client {
	tr := &http.Transport{
		MaxIdleConns:        32,
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: 8 * time.Second,
	}
	if !allowPrivate {
		guardian := ssrf.New(ssrf.WithAnyPort())
		tr.DialContext = (&net.Dialer{
			Timeout:   8 * time.Second,
			KeepAlive: 30 * time.Second,
			Control:   guardian.Safe,
		}).DialContext
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// ValidateWebhookURL ensures webhook URLs are absolute HTTPS (or http://localhost in dev).
func ValidateWebhookURL(raw string, allowHTTP bool) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	u, err := url.Parse(s)
	if err != nil || !u.IsAbs() || u.Host == "" {
		return fmt.Errorf("webhook_url must be a valid absolute URL")
	}
	if u.User != nil {
		return fmt.Errorf("webhook_url must not embed credentials")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && !(allowHTTP && scheme == "http") {
		return fmt.Errorf("webhook_url must use https")
	}
	return nil
}

// ValidateRedirectURL validates an optional HTTPS redirect_url (<= 2048 bytes, no embedded creds).
func ValidateRedirectURL(raw string, allowHTTP bool) error {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if len(s) > 2048 {
		return fmt.Errorf("redirect_url exceeds 2048 characters")
	}
	u, err := url.Parse(s)
	if err != nil || !u.IsAbs() || u.Host == "" || u.User != nil {
		return fmt.Errorf("invalid redirect_url")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && !(allowHTTP && scheme == "http") {
		return fmt.Errorf("redirect_url must use https")
	}
	return nil
}

// ValidateIPAllowlist verifies every entry is a valid IP address or CIDR prefix.
func ValidateIPAllowlist(entries []string) error {
	for _, raw := range entries {
		e := strings.TrimSpace(raw)
		if e == "" {
			continue
		}
		if strings.Contains(e, "/") {
			if _, err := netip.ParsePrefix(e); err != nil {
				return fmt.Errorf("invalid CIDR prefix %q", e)
			}
		} else {
			if _, err := netip.ParseAddr(e); err != nil {
				return fmt.Errorf("invalid IP address %q", e)
			}
		}
	}
	return nil
}

// IPAllowed checks whether clientIP matches a JSON array of IPs or CIDRs.
// Empty allowlist allows all; malformed JSON fails CLOSED (returns false).
func IPAllowed(clientIP, allowlistJSON string) bool {
	trimmed := strings.TrimSpace(allowlistJSON)
	if trimmed == "" || trimmed == "[]" || trimmed == "null" {
		return true
	}
	var entries []string
	if err := json.Unmarshal([]byte(trimmed), &entries); err != nil {
		return false
	}
	if len(entries) == 0 {
		return true
	}
	addr, err := netip.ParseAddr(strings.TrimSpace(clientIP))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, entry := range entries {
		e := strings.TrimSpace(entry)
		if e == "" {
			continue
		}
		if strings.Contains(e, "/") {
			if p, err := netip.ParsePrefix(e); err == nil && p.Contains(addr) {
				return true
			}
		} else if a, err := netip.ParseAddr(e); err == nil && a.Unmap() == addr {
			return true
		}
	}
	return false
}

// SanitizeCSVCell defends against CWE-1236 spreadsheet formula injection.
func SanitizeCSVCell(v string) string {
	if v == "" {
		return ""
	}
	check := strings.TrimLeft(v, " ")
	if check == "" {
		return v
	}
	switch check[0] {
	case '=', '+', '-', '@', '\t', '\r', '\n':
		return "'" + v
	default:
		switch v[0] {
		case '\t', '\r', '\n':
			return "'" + v
		}
		return v
	}
}
