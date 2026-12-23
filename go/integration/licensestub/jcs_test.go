package licensestub

import "testing"

// TestJCSCanonicalBytes checks the canonical form of RFC 8785 against expected bytes written by hand.
func TestJCSCanonicalBytes(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   any
		want string
	}{
		{
			// UTF-16 order: "B" 0x42, "a" 0x61, U+1F600 (D83D DE00), U+FF5E. UTF-8 byte order would put U+FF5E before U+1F600.
			"keys sorted by UTF-16 code units, a non-BMP key before U+FF5E",
			map[string]any{"\uFF5E": 1, "\U0001F600": 2, "a": 3, "B": 4},
			"{\"B\":4,\"a\":3,\"\U0001F600\":2,\"\uFF5E\":1}",
		},
		{
			"U+2028, U+2029 and the HTML characters stay raw",
			map[string]any{"s": "a\u2028b\u2029c<>&"},
			"{\"s\":\"a\u2028b\u2029c<>&\"}",
		},
		{
			"control characters use the short escapes or lowercase \\u00xx, DEL stays raw",
			map[string]any{"c": "\x00\x01\b\t\n\f\r\x1f\x7f"},
			"{\"c\":\"\\u0000\\u0001\\b\\t\\n\\f\\r\\u001f\x7f\"}",
		},
		{
			"quote and backslash are escaped",
			map[string]any{"q": "say \"hi\" \\ done"},
			`{"q":"say \"hi\" \\ done"}`,
		},
		{
			"non-BMP characters in values stay raw",
			map[string]any{"e": "x\U0001F600y"},
			"{\"e\":\"x\U0001F600y\"}",
		},
		{
			"nested objects and arrays, no whitespace, array order kept",
			map[string]any{"z": []any{3, map[string]any{"b": []any{}, "a": map[string]any{}}, "x"}, "m": nil, "t": true},
			`{"m":null,"t":true,"z":[3,{"a":{},"b":[]},"x"]}`,
		},
		{
			"integers have no exponent and no fraction",
			map[string]any{"a": 0, "b": -5, "c": int64(100000000000), "d": float64(3)},
			`{"a":0,"b":-5,"c":100000000000,"d":3}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(jcs(tc.in)); got != tc.want {
				t.Errorf("jcs = %q\nwant  %q", got, tc.want)
			}
		})
	}
}
