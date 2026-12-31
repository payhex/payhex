package kit

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

const cryptoEnvelopeVersion byte = 0x01

// ParseMasterKey accepts a 32-byte key encoded as 64 hex chars or standard/raw base64.
func ParseMasterKey(raw string) ([]byte, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, fmt.Errorf("empty master encryption key")
	}
	if len(s) == 64 {
		if b, err := hex.DecodeString(s); err == nil && len(b) == 32 {
			return b, nil
		}
	}
	if b, err := base64.StdEncoding.DecodeString(s); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil && len(b) == 32 {
		return b, nil
	}
	return nil, fmt.Errorf("master encryption key must decode to exactly 32 bytes")
}

// EncryptEnvelope encrypts plaintext with AES-256-GCM + row-level AAD and returns base64.
func EncryptEnvelope(key []byte, aad, plaintext string) (string, error) {
	if len(key) != 32 {
		return "", fmt.Errorf("invalid key length %d", len(key))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nil, nonce, []byte(plaintext), []byte(aad))
	out := make([]byte, 0, 1+len(nonce)+len(sealed))
	out = append(out, cryptoEnvelopeVersion)
	out = append(out, nonce...)
	out = append(out, sealed...)
	return base64.StdEncoding.EncodeToString(out), nil
}

// DecryptEnvelope verifies AAD and decrypts a version-1 AES-256-GCM envelope.
func DecryptEnvelope(key []byte, aad, encoded string) (string, error) {
	if len(key) != 32 {
		return "", fmt.Errorf("invalid key length %d", len(key))
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", fmt.Errorf("decode envelope: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	minLen := 1 + gcm.NonceSize() + gcm.Overhead()
	if len(raw) < minLen || raw[0] != cryptoEnvelopeVersion {
		return "", fmt.Errorf("invalid or unsupported crypto envelope")
	}
	nonce := raw[1 : 1+gcm.NonceSize()]
	ciphertext := raw[1+gcm.NonceSize():]
	pt, err := gcm.Open(nil, nonce, ciphertext, []byte(aad))
	if err != nil {
		return "", fmt.Errorf("decrypt envelope: %w", err)
	}
	return string(pt), nil
}
