package cli

import "testing"

func TestCleanRemovesControlCharactersAndEscapeSequences(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"plain text", "a [31m b; é 漢 🙂 …", "a [31m b; é 漢 🙂 …"},
		{"newline and tab stay", "a\n\tb\n", "a\n\tb\n"},
		{"C0", "a\x00b\x01c\x07d\x08e\x0bf\x0cg\rh\x0ei\x1fj", "abcdefghij"},
		{"DEL", "a\x7fb", "ab"},
		{"C1", "a\u0080b\u0085c\u009fd", "abcd"},
		{"bidirectional embeddings and overrides", "a\u202ab\u202bc\u202cd\u202de\u202ef", "abcdef"},
		{"bidirectional isolates", "a\u2066b\u2067c\u2068d\u2069e", "abcde"},
		{"colour", "\x1b[1;31mred\x1b[0m.", "red."},
		{"cursor and screen", "a\x1b[2J\x1b[10;20Hb\x1b[?25lc", "abc"},
		{"window title ended by BEL", "a\x1b]0;title\x07b", "ab"},
		{"clipboard ended by ST", "a\x1b]52;c;aGVsbG8=\x1b\\b", "ab"},
		{"link", "\x1b]8;;http://example.test\x1b\\text\x1b]8;;\x1b\\", "text"},
		{"device control string", "a\x1bPq#0;2;0\x1b\\b", "ab"},
		{"two characters", "a\x1bcb\x1b7c", "abc"},
		{"character set", "a\x1b(Bb", "ab"},
		{"lone 8-bit byte that is not UTF-8", "a\x9b31mb", "a\ufffd31mb"},
		{"C1 control sequence", "a\u009b31mb", "ab"},
		{"C1 operating system command", "a\u009d0;title\u009cb", "ab"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := clean(c.text); got != c.want {
				t.Errorf("clean(%q) = %q, want %q", c.text, got, c.want)
			}
		})
	}
}
