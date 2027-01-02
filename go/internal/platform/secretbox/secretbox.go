// Package secretbox encrypts a small secret with a key derived from the app secret. The format is the one already stored, so
// existing secrets stay readable:
// `enc1.<iv>.<ciphertext>`, both parts base64url, AES-256-GCM with a key from HKDF-SHA-256 and a fixed info string.
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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

const (
	// hintCharacters is how much of the end of a secret may be stored in clear and shown.
	hintCharacters = 4
	// minHinted keeps the shown characters a small part of the secret: a shorter secret shows none.
	minHinted = 12
)

// Hint is what of a secret may be shown: its last characters, or nothing for a short one.
func Hint(secret string) string {
	runes := []rune(secret)
	if len(runes) < minHinted {
		return ""
	}
	return string(runes[len(runes)-hintCharacters:])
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

// SHA256Base64 is the SHA-256 of secret as base64url without padding: the form in which a key is stored.
func SHA256Base64(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// SHA256Hex is the SHA-256 of secret as lowercase hex: the form in which an environment API key is stored.
func SHA256Hex(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}
