package auth

import "testing"

func TestTrustedURLRefusesControlAndEncodedSlashes(t *testing.T) {
	for _, raw := range []string{"/\t/evil.test", "/\n/evil.test", "/%2f/evil.test", "/%5Cevil.test", "//evil.test", "/\\evil.test", "/a\x7f"} {
		if TrustedURL(raw, "https://app.test") {
			t.Errorf("%q must be refused", raw)
		}
	}
	if !TrustedURL("/org/x?y=1", "https://app.test") {
		t.Error("a plain path is trusted")
	}
	if got := resolveURL("/\t/evil.test", "https://app.test/api/auth"); got != "/" {
		t.Errorf("resolveURL passed %q through", got)
	}
	if got := withQuery("/\t/evil.test", "error", "x"); got != "/" {
		t.Errorf("withQuery passed %q through", got)
	}
}
