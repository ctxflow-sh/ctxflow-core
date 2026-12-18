// Package secretbox encrypts a small secret with a key derived from the app secret. The format is the one of the
// TypeScript core (server/utils/secret-box.ts), so both servers can read what the other wrote:
// `enc1.<iv>.<ciphertext>`, both parts base64url, AES-256-GCM with a key from HKDF-SHA-256 and a fixed info string.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
)

const (
	prefix  = "enc1."
	info    = "ctxflow-secret-box-v1"
	keySize = 32
)

func newGCM(secret string) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, info, keySize)
	if err != nil {
		return nil, fmt.Errorf("derive key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm: %w", err)
	}
	return gcm, nil
}

// Encrypt seals value with a key derived from secret.
func Encrypt(value, secret string) (string, error) {
	gcm, err := newGCM(secret)
	if err != nil {
		return "", err
	}
	iv := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(iv); err != nil {
		return "", fmt.Errorf("random iv: %w", err)
	}
	sealed := gcm.Seal(nil, iv, []byte(value), nil)
	enc := base64.RawURLEncoding
	return prefix + enc.EncodeToString(iv) + "." + enc.EncodeToString(sealed), nil
}

// Decrypt opens the output of Encrypt. It reports false when value is not one, or secret is not the one used.
func Decrypt(value, secret string) (string, bool) {
	rest, ok := strings.CutPrefix(value, prefix)
	if !ok {
		return "", false
	}
	ivText, dataText, ok := strings.Cut(rest, ".")
	if !ok {
		return "", false
	}
	enc := base64.RawURLEncoding
	iv, err := enc.DecodeString(ivText)
	if err != nil {
		return "", false
	}
	data, err := enc.DecodeString(dataText)
	if err != nil {
		return "", false
	}
	gcm, err := newGCM(secret)
	if err != nil || len(iv) != gcm.NonceSize() {
		return "", false
	}
	plain, err := gcm.Open(nil, iv, data, nil)
	if err != nil {
		return "", false
	}
	return string(plain), true
}
