package kit

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/sha3"
)

const maxMetadataBytes = 4096

// NewID generates a time-ordered prefixed UUIDv7 identifier (e.g. "app_...", "txf_...").
func NewID(prefix string) string {
	u, err := uuid.NewV7()
	if err != nil {
		u = uuid.New()
	}
	return prefix + "_" + strings.ReplaceAll(u.String(), "-", "")
}

// NowUTC returns the current UTC timestamp in RFC3339 format.
func NowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// RandomBytes returns n cryptographically secure random bytes.
func RandomBytes(n int) ([]byte, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return nil, fmt.Errorf("crypto rand: %w", err)
	}
	return b, nil
}

// RandomHex32 returns a 0x-prefixed 32-byte lowercase hex string (66 chars) for CREATE2 salts.
func RandomHex32() (string, error) {
	b, err := RandomBytes(32)
	if err != nil {
		return "", err
	}
	return "0x" + hex.EncodeToString(b), nil
}

// NewPublicToken returns a URL-safe opaque token for hosted checkout links.
func NewPublicToken() (string, error) {
	b, err := RandomBytes(20)
	if err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// NewAPIKey generates a Stripe-style PayHex API key ("ph_live_<hex>") and its SHA-256 hash.
func NewAPIKey() (raw string, hash string, err error) {
	b, err := RandomBytes(24)
	if err != nil {
		return "", "", err
	}
	raw = "ph_live_" + hex.EncodeToString(b)
	return raw, HashToken(raw), nil
}

// NewWebhookSecret generates a Standard Webhooks compatible secret ("whsec_<base64>").
func NewWebhookSecret() (string, error) {
	b, err := RandomBytes(32)
	if err != nil {
		return "", err
	}
	return "whsec_" + base64.StdEncoding.EncodeToString(b), nil
}

// HashToken computes an irreversible lowercase SHA-256 hex digest.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

// Keccak256 computes legacy Ethereum Keccak-256.
func Keccak256(data ...[]byte) []byte {
	h := sha3.NewLegacyKeccak256()
	for _, chunk := range data {
		_, _ = h.Write(chunk)
	}
	return h.Sum(nil)
}

// AppHashHex computes keccak256(appID) as 0x-prefixed 32-byte lowercase hex.
func AppHashHex(appID string) string {
	return "0x" + hex.EncodeToString(Keccak256([]byte(appID)))
}

// NormalizeAddress validates and lowercases a 20-byte 0x EVM address.
func NormalizeAddress(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		s = s[2:]
	}
	if len(s) != 40 {
		return "", false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return "", false
		}
	}
	return "0x" + strings.ToLower(s), true
}

// EIP55Checksum returns the EIP-55 mixed-case checksum form of an EVM address.
func EIP55Checksum(raw string) string {
	norm, ok := NormalizeAddress(raw)
	if !ok {
		return strings.TrimSpace(raw)
	}
	lower40 := norm[2:]
	hashHex := hex.EncodeToString(Keccak256([]byte(lower40)))
	var b strings.Builder
	b.Grow(42)
	b.WriteString("0x")
	for i := range 40 {
		c := lower40[i]
		if c >= 'a' && c <= 'f' && hashHex[i] >= '8' {
			b.WriteByte(c - ('a' - 'A'))
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// NormalizeHex32 validates a 32-byte 0x hex string (tx hash or salt).
func NormalizeHex32(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") {
		s = s[2:]
	}
	if len(s) != 64 {
		return "", false
	}
	for i := range len(s) {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return "", false
		}
	}
	return "0x" + strings.ToLower(s), true
}

// MarshalMetadata validates and serializes an optional flat string map (<= 4KB JSON) for API/webhook passthrough.
func MarshalMetadata(meta map[string]string) (string, error) {
	if len(meta) == 0 {
		return "{}", nil
	}
	if len(meta) > 32 {
		return "", fmt.Errorf("metadata supports at most 32 keys")
	}
	clean := make(map[string]string, len(meta))
	for k, v := range meta {
		kk := strings.TrimSpace(k)
		if kk == "" || len(kk) > 64 {
			return "", fmt.Errorf("metadata keys must be 1-64 characters")
		}
		if len(v) > 512 {
			return "", fmt.Errorf("metadata value for %q exceeds 512 characters", kk)
		}
		clean[kk] = v
	}
	b, err := json.Marshal(clean)
	if err != nil {
		return "", err
	}
	if len(b) > maxMetadataBytes {
		return "", fmt.Errorf("metadata exceeds %d bytes", maxMetadataBytes)
	}
	return string(b), nil
}

// ParseMetadata decodes a stored metadata_json string into a clean non-nil string map.
func ParseMetadata(raw string) map[string]string {
	out := map[string]string{}
	if strings.TrimSpace(raw) == "" || raw == "{}" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		return map[string]string{}
	}
	return out
}
