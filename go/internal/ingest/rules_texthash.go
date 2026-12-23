package ingest

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// The plain content hash of a retrieved document text: the same normalization and sha256 as `normalize_text` and
// `plain_text_hash` of the ctxflow SDK. The ingest takes the text off the span, so the hash is made here, before, and
// kept as a derived attribute.

const (
	// derivedHashPrefix is the prefix of the derived attributes the ingest adds to a span: prefix + content key holds
	// the plain sha256 (64 lowercase hex) of the text of that content attribute.
	derivedHashPrefix = "ctxflow_core.hash."
	// derivedURLSourceKey marks which content attribute the ingest took URL parts from (url.full or http.url).
	derivedURLSourceKey = "ctxflow_core.derived.url_source"
)

// whiteSpaceRun is Unicode White_Space as an explicit class.
var whiteSpaceRun = regexp.MustCompile("[\t-\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+")

// hashedContentKey is the content attributes whose text hash the core derives: the documents a retrieval returned and those a rerank received and returned.
var hashedContentKey = regexp.MustCompile(`^(?:retrieval\.documents|reranker\.(?:input|output)_documents)\.\d+\.document\.content$`)

// normalizeText is Unicode NFC, every run of Unicode whitespace as one space, trimmed. Case is kept.
func normalizeText(text string) string {
	collapsed := whiteSpaceRun.ReplaceAllString(norm.NFC.String(text), " ")
	return strings.TrimSuffix(strings.TrimPrefix(collapsed, " "), " ")
}

// plainTextHash is the sha256 (hex) of the UTF-8 bytes of the normalized text; false when nothing is left.
func plainTextHash(text string) (string, bool) {
	normalized := normalizeText(text)
	if normalized == "" {
		return "", false
	}
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:]), true
}

// derivedHashes is the derived hash attributes of the content attributes of a span (those that have a string text).
func derivedHashes(content []KeyValue) []KeyValue {
	var out []KeyValue
	for _, a := range content {
		if !hashedContentKey.MatchString(a.Key) || a.Value == nil || a.Value.String == nil {
			continue
		}
		if hash, ok := plainTextHash(*a.Value.String); ok {
			out = append(out, KeyValue{Key: derivedHashPrefix + a.Key, Value: &AnyValue{String: &hash}})
		}
	}
	return out
}
