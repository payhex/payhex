package kit

import (
	"regexp"
	"strings"
)

var (
	reHexKey   = regexp.MustCompile(`(?i)\b(0x)?[0-9a-f]{64}\b`)
	reBearer   = regexp.MustCompile(`(?i)(bearer\s+|ph_live_|whsec_)[a-z0-9_\-+/=]+`)
	reURLCreds = regexp.MustCompile(`(https?://)([^/@\s]+@)`)
	reAPIParam = regexp.MustCompile(`(?i)([?&](api[_-]?key|key|token|secret)=)([^&\s]+)`)
)

// RedactSensitive scrubs private keys, API keys, webhook secrets, and RPC key query parameters.
func RedactSensitive(raw string) string {
	s := reURLCreds.ReplaceAllString(raw, `${1}[REDACTED]@`)
	s = reAPIParam.ReplaceAllString(s, `${1}[REDACTED]`)
	s = reBearer.ReplaceAllString(s, `[REDACTED]`)
	s = reHexKey.ReplaceAllStringFunc(s, func(m string) string {
		if strings.HasPrefix(strings.ToLower(m), "0x") {
			return m
		}
		return "[REDACTED_HEX]"
	})
	return s
}
