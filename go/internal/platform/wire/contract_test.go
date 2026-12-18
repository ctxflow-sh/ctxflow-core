package wire_test

import (
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/secretbox"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The expected values come from the TypeScript core (node:crypto and Date.toISOString), not from this package. These
// formulas are stored or linked: a change breaks saved keys, sessions, tokens or links.

func TestStoredHashes(t *testing.T) {
	// Environment API keys: lowercase hex (server/api-keys/api-keys.rules.ts).
	if got, want := secretbox.SHA256Hex("ctx_e6ced197_secret"),
		"68d266cb51a583061f544e1ffe05771252ed21c5181485770b894fb4a8b38089"; got != want {
		t.Errorf("SHA256Hex = %s, want %s", got, want)
	}
	// Session tokens, service keys, OAuth secrets: base64url without padding (server/oauth/oauth.repo.ts).
	if got, want := secretbox.SHA256Base64("ocYCIr9cc6IvYoCVGiD6t4h8g1O6FeKm"),
		"0AcVOiGrCDnHfvp6fJ--p4Ajt9cR_SAVZvRUaMTffo8"; got != want {
		t.Errorf("SHA256Base64 = %s, want %s", got, want)
	}
}

func TestStableRef(t *testing.T) {
	// server/utils/ref.ts stableRef.
	cases := []struct {
		scope string
		parts []string
		want  string
	}{
		{"trace", []string{"env-1", "5703fda24a6dfdafe8969e96be6f95f1"}, "vfb7ZLli-ZWbtBOtIwB0fw"},
		{"conversation", []string{"", "conv-ñ-😀"}, "yLd1F2FD7jqtVqou87amGA"},
	}
	for _, c := range cases {
		if got := wire.StableRef(c.scope, c.parts...); got != c.want {
			t.Errorf("StableRef(%q, %q) = %s, want %s", c.scope, c.parts, got, c.want)
		}
	}
}

func TestISO(t *testing.T) {
	// Date.prototype.toISOString of the same instants.
	cases := []struct {
		t    time.Time
		want string
	}{
		{time.UnixMilli(0), "1970-01-01T00:00:00.000Z"},
		{time.UnixMilli(1766049388191).Add(999 * time.Microsecond), "2025-12-18T09:16:28.191Z"}, // truncated, not rounded
		{time.UnixMilli(-1), "1969-12-31T23:59:59.999Z"},
		{time.UnixMilli(253402300799999), "9999-12-31T23:59:59.999Z"},
		{time.UnixMilli(1766049388191).In(time.FixedZone("x", -5*3600-1800)), "2025-12-18T09:16:28.191Z"},
	}
	for _, c := range cases {
		if got := wire.ISO(c.t); got != c.want {
			t.Errorf("ISO(%v) = %s, want %s", c.t, got, c.want)
		}
	}
}
