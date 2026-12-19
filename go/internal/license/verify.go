package license

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/jsnum"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// What a cert is made of.
const (
	// CertVersion is the version of the cert payload this core understands.
	CertVersion = 1
	// SigningPrefix is put before the canonical payload to make the signed bytes.
	SigningPrefix = "ctxflow-license-v1\n"
	// MaxCertSignatures is the most signatures an envelope may carry.
	MaxCertSignatures = 8
	// AlgEd25519 is the one signature algorithm this build verifies.
	AlgEd25519 = "Ed25519"
)

// The reasons a cert is refused. They are the data.reason of a LICENSE_REJECTED answer.
const (
	reasonMalformed          Reason = "malformed"
	reasonTooManySignatures  Reason = "too_many_signatures"
	reasonDuplicateSignature Reason = "duplicate_signature"
	reasonPayloadValues      Reason = "payload_values"
	reasonBadSignature       Reason = "bad_signature"
	reasonMissingSignature   Reason = "missing_signature"
	reasonUnknownVersion     Reason = "unknown_version"
	reasonInvalidPayload     Reason = "invalid_payload"
	reasonIatAfterExp        Reason = "iat_after_exp"
	reasonWrongInstance      Reason = "wrong_instance"
	reasonWrongScope         Reason = "wrong_scope"
	reasonWrongOrg           Reason = "wrong_org"
)

// KeyringEntry is a trusted public key: PublicKey is the raw key, base64url.
type KeyringEntry struct {
	Alg       string `json:"alg"`
	Kid       string `json:"kid"`
	PublicKey string `json:"publicKey"`
}

// Keyring is the trusted keys, and the algorithms of which a cert needs a valid signature.
type Keyring struct {
	RequiredAlgs []string
	Keys         []KeyringEntry
}

// VerifyContext is what a cert is checked against.
type VerifyContext struct {
	// InstanceID is the instance_id of this instance: a cert bound to another one is invalid.
	InstanceID string
	// Scope is the scope the cert must have: an instance cert and an org cert are never interchangeable.
	Scope Scope
	// OrgID is, for an org cert, the org it must be bound to. Without it any org passes (the caller reads it).
	OrgID string
}

// KidOf is the first 16 hex characters of the SHA-256 of a raw public key (base64url).
func KidOf(publicKey string) (string, bool) {
	raw, ok := fromBase64URL(publicKey)
	if !ok {
		return "", false
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:8]), true
}

var base64URL = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// fromBase64URL decodes unpadded base64url; false when it is not.
func fromBase64URL(text string) ([]byte, bool) {
	if !base64URL.MatchString(text) || len(text)%4 == 1 {
		return nil, false
	}
	out, err := base64.RawURLEncoding.DecodeString(text)
	return out, err == nil
}

// signatureHolds checks one signature against the bytes: false when the key is bad, the signature is not base64url
// or it does not verify.
func signatureHolds(entry KeyringEntry, sig string, message []byte) bool {
	if entry.Alg != AlgEd25519 {
		return false
	}
	publicKey, okKey := fromBase64URL(entry.PublicKey)
	signature, okSig := fromBase64URL(sig)
	if !okKey || !okSig || len(publicKey) != ed25519.PublicKeySize {
		return false
	}
	return ed25519.Verify(publicKey, message, signature)
}

// signature is one signature of the envelope.
type signature struct {
	alg, kid, sig string
}

// envelopeParts parses the raw text into the payload tree and the signatures. The payload comes from the raw parse,
// never from a typed copy: the signed bytes are what the signer canonicalized.
func envelopeParts(raw string) (map[string]any, []signature, Reason) {
	var tree any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&tree); err != nil {
		return nil, nil, reasonMalformed
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, nil, reasonMalformed
	}
	envelope, ok := toTree(tree).(map[string]any)
	if !ok {
		return nil, nil, reasonMalformed
	}
	payload, ok := envelope["payload"].(map[string]any)
	if !ok {
		return nil, nil, reasonMalformed
	}
	list, ok := envelope["signatures"].([]any)
	if !ok || len(list) == 0 {
		return nil, nil, reasonMalformed
	}
	sigs := make([]signature, 0, len(list))
	for _, item := range list {
		obj, _ := item.(map[string]any)
		alg, okAlg := obj["alg"].(string)
		kid, okKid := obj["kid"].(string)
		sig, okSig := obj["sig"].(string)
		if !okAlg || !okKid || !okSig ||
			wire.UTF16Len(alg) < 1 || wire.UTF16Len(alg) > 32 || wire.UTF16Len(kid) < 1 || wire.UTF16Len(kid) > 64 || wire.UTF16Len(sig) < 1 || wire.UTF16Len(sig) > 8192 {
			return nil, nil, reasonMalformed
		}
		sigs = append(sigs, signature{alg, kid, sig})
	}
	if len(sigs) > MaxCertSignatures {
		return nil, nil, reasonTooManySignatures
	}
	return payload, sigs, ""
}

// toTree turns the decoder's json.Number into float64, as JSON.parse reads every number. A number that is not a
// finite float64 becomes NaN, which no allowed value accepts.
func toTree(v any) any {
	switch t := v.(type) {
	case json.Number:
		f, err := strconv.ParseFloat(string(t), 64)
		if err != nil {
			return math.NaN()
		}
		return f
	case []any:
		for i := range t {
			t[i] = toTree(t[i])
		}
	case map[string]any:
		for k := range t {
			t[k] = toTree(t[k])
		}
	}
	return v
}

// safeInteger is true for a number that holds an integer value that JavaScript can represent exactly.
func safeInteger(f float64) bool {
	return !math.IsNaN(f) && !math.IsInf(f, 0) && f == math.Trunc(f) && math.Abs(f) <= jsnum.MaxSafeInteger
}

// allowedValue is true when every value is a string, boolean, array, object or safe integer (no float, no null).
func allowedValue(v any) bool {
	switch t := v.(type) {
	case string, bool:
		return true
	case float64:
		return safeInteger(t)
	case []any:
		return slices.IndexFunc(t, func(item any) bool { return !allowedValue(item) }) < 0
	case map[string]any:
		for _, item := range t {
			if !allowedValue(item) {
				return false
			}
		}
		return true
	}
	return false
}

// allowedPayloadValues is allowedValue for a cert payload, with one exception: a value of limits may be null (no
// limit for that name). A null anywhere else is still refused.
func allowedPayloadValues(payload map[string]any) bool {
	for key, value := range payload {
		if key == "limits" {
			continue
		}
		if !allowedValue(value) {
			return false
		}
	}
	limits, present := payload["limits"]
	if !present {
		return true
	}
	if obj, ok := limits.(map[string]any); ok {
		for _, value := range obj {
			if value != nil && !allowedValue(value) {
				return false
			}
		}
		return true
	}
	return allowedValue(limits)
}

// canonical writes v as RFC 8785 (JCS) text. A cert payload holds only strings, booleans, safe integers, null,
// arrays and objects, so no float formatting is needed. Keys sort by UTF-16 code units.
func canonical(buf *bytes.Buffer, v any) {
	switch t := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		buf.WriteString(strconv.FormatBool(t))
	case float64:
		buf.WriteString(strconv.FormatInt(int64(t), 10))
	case string:
		quote(buf, t)
	case []any:
		buf.WriteByte('[')
		for i, item := range t {
			if i > 0 {
				buf.WriteByte(',')
			}
			canonical(buf, item)
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			return slices.Compare(utf16.Encode([]rune(keys[i])), utf16.Encode([]rune(keys[j]))) < 0
		})
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			quote(buf, k)
			buf.WriteByte(':')
			canonical(buf, t[k])
		}
		buf.WriteByte('}')
	}
}

const hexDigits = "0123456789abcdef"

// quote writes s as JSON.stringify does: only the quote, the backslash and the control characters are escaped.
func quote(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			buf.WriteString(`\"`)
		case r == '\\':
			buf.WriteString(`\\`)
		case r == '\b':
			buf.WriteString(`\b`)
		case r == '\f':
			buf.WriteString(`\f`)
		case r == '\n':
			buf.WriteString(`\n`)
		case r == '\r':
			buf.WriteString(`\r`)
		case r == '\t':
			buf.WriteString(`\t`)
		case r < 0x20:
			buf.WriteString(`\u00`)
			buf.WriteByte(hexDigits[r>>4])
			buf.WriteByte(hexDigits[r&0xf])
		default:
			buf.WriteRune(r)
		}
	}
	buf.WriteByte('"')
}

// checkSignatures applies the signature policy to sigs over message; "" when it holds.
func checkSignatures(sigs []signature, keyring Keyring, message []byte) Reason {
	seen := map[[2]string]bool{}
	verified := map[string]bool{}
	for _, s := range sigs {
		id := [2]string{s.alg, s.kid}
		if seen[id] {
			return reasonDuplicateSignature
		}
		seen[id] = true
		i := slices.IndexFunc(keyring.Keys, func(k KeyringEntry) bool { return k.Alg == s.alg && k.Kid == s.kid })
		if i < 0 {
			// An alg or kid this build does not know says nothing about the cert.
			continue
		}
		if !signatureHolds(keyring.Keys[i], s.sig, message) {
			return reasonBadSignature
		}
		verified[s.alg] = true
	}
	for _, alg := range keyring.RequiredAlgs {
		if !verified[alg] {
			return reasonMissingSignature
		}
	}
	return ""
}

// VerifyCert verifies a cert (raw JSON text) against a keyring. Order: parse the raw JSON, canonicalize the raw
// payload (RFC 8785), verify "ctxflow-license-v1\n" || JCS(payload), and only then validate the payload.
//
// Policy: a signature whose (alg, kid) is in the keyring and fails invalidates the cert; a signature that is not in
// the keyring is ignored; every required alg needs a valid signature; at most 8 signatures, no repeated (alg, kid).
// It reports the reason it refused, and never panics on bad input.
func VerifyCert(raw string, keyring Keyring, ctx VerifyContext) (Payload, Reason) {
	tree, sigs, reason := envelopeParts(raw)
	if reason != "" {
		return Payload{}, reason
	}
	if !allowedPayloadValues(tree) {
		return Payload{}, reasonPayloadValues
	}
	var buf bytes.Buffer
	buf.WriteString(SigningPrefix)
	canonical(&buf, tree)
	if reason := checkSignatures(sigs, keyring, buf.Bytes()); reason != "" {
		return Payload{}, reason
	}
	return checkPayload(tree, ctx)
}

// checkPayload validates the signed payload and binds it to this instance, scope and org.
func checkPayload(tree map[string]any, ctx VerifyContext) (Payload, Reason) {
	if v, ok := tree["v"].(float64); !ok || v != CertVersion {
		return Payload{}, reasonUnknownVersion
	}
	p, ok := parsePayload(tree)
	if !ok {
		return Payload{}, reasonInvalidPayload
	}
	switch {
	case p.Iat > p.Exp:
		return Payload{}, reasonIatAfterExp
	case p.InstanceID != ctx.InstanceID:
		return Payload{}, reasonWrongInstance
	case p.Scope != ctx.Scope:
		return Payload{}, reasonWrongScope
	case p.Scope == ScopeOrg && ctx.OrgID != "" && p.OrgID != ctx.OrgID:
		return Payload{}, reasonWrongOrg
	}
	return p, ""
}

// nonEmpty reads a string field that must not be empty.
func nonEmpty(tree map[string]any, key string) (string, bool) {
	s, ok := tree[key].(string)
	return s, ok && s != ""
}

// epoch reads a field that must be a non-negative integer.
func epoch(tree map[string]any, key string) (int64, bool) {
	f, ok := tree[key].(float64)
	return int64(f), ok && safeInteger(f) && f >= 0
}

// parsePayload reads the cert fields from the tree (unknown fields are ignored); false when one is missing or has
// the wrong type.
func parsePayload(tree map[string]any) (Payload, bool) {
	var p Payload
	var ok [6]bool
	p.LicenseID, ok[0] = nonEmpty(tree, "license_id")
	p.InstanceID, ok[1] = nonEmpty(tree, "instance_id")
	p.Plan, ok[2] = nonEmpty(tree, "plan")
	p.Iat, ok[3] = epoch(tree, "iat")
	p.Exp, ok[4] = epoch(tree, "exp")
	p.SubEnd, ok[5] = epoch(tree, "sub_end")
	if slices.Contains(ok[:], false) {
		return Payload{}, false
	}
	var good bool
	if p.Features, good = stringList(tree["features"]); !good {
		return Payload{}, false
	}
	if p.Limits, good = limitValues(tree["limits"]); !good {
		return Payload{}, false
	}
	switch tree["scope"] {
	case string(ScopeInstance):
		p.Scope = ScopeInstance
	case string(ScopeOrg):
		p.Scope = ScopeOrg
		if p.OrgID, good = nonEmpty(tree, "org_id"); !good {
			return Payload{}, false
		}
	default:
		return Payload{}, false
	}
	return p, true
}

// stringList reads an array of strings.
func stringList(v any) ([]string, bool) {
	list, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, item := range list {
		s, ok := item.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// limitValues reads the limits object: each value a positive integer, or null for no limit.
func limitValues(v any) (map[string]*int64, bool) {
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	out := make(map[string]*int64, len(obj))
	for name, value := range obj {
		if value == nil {
			out[name] = nil
			continue
		}
		f, ok := value.(float64)
		if !ok || !safeInteger(f) || f < 1 {
			return nil, false
		}
		n := int64(f)
		out[name] = &n
	}
	return out, true
}
