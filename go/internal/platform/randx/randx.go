// Package randx draws random strings from the system random source.
package randx

import (
	"crypto/rand"
	"fmt"
	"math/big"
)

// Alphabets of generated values.
const (
	Letters      = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	Digits       = "0123456789"
	Alphanumeric = Letters + Digits
)

// String returns n characters of alphabet, drawn uniformly from the system random source.
func String(n int, alphabet string) (string, error) {
	out := make([]byte, n)
	limit := big.NewInt(int64(len(alphabet)))
	for i := range out {
		v, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", fmt.Errorf("random source: %w", err)
		}
		out[i] = alphabet[v.Int64()]
	}
	return string(out), nil
}
