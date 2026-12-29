package cli

import (
	"bytes"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Recorded data is not trusted: it can carry sequences that move the cursor of a terminal, rewrite its title or its
// clipboard, or reorder the text a person reads.
var (
	// escapeSequences are the whole ANSI sequences, with their 7-bit and 8-bit introducers: control sequences, the ones
	// that carry a string up to its terminator, and the short ones.
	escapeSequences = regexp.MustCompile(`(\x1b\[|\x{9b})[0-?]*[ -/]*[@-~]` +
		`|(\x1b[\]PX^_]|[\x{90}\x{98}\x{9d}-\x{9f}])[^\x07\x1b\x{9c}]*(\x07|\x1b\\|\x{9c})` +
		`|\x1b[ -/]*[0-~]`)
	// controls are C0 but newline and tab, DEL, C1 and the bidirectional controls.
	controls = regexp.MustCompile(`[\x00-\x08\x0b-\x1f\x7f-\x{9f}\x{202a}-\x{202e}\x{2066}-\x{2069}]`)
)

// clean removes from a text what must not reach a terminal.
func clean(text string) string {
	// A lone byte such as 0x9B is not UTF-8, but a terminal may still obey it.
	text = strings.ToValidUTF8(text, string(utf8.RuneError))
	return controls.ReplaceAllString(escapeSequences.ReplaceAllString(text, ""), "")
}

// cleaning cleans every message written to out. Each message has to arrive in one write.
type cleaning struct{ out io.Writer }

func (c cleaning) Write(p []byte) (int, error) {
	if _, err := io.WriteString(c.out, clean(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// escapeJSON writes as \uXXXX the characters that JSON allows raw and a terminal would obey. They only occur inside
// strings, so the value does not change.
func escapeJSON(data []byte) []byte {
	var out bytes.Buffer
	for len(data) > 0 {
		r, size := utf8.DecodeRune(data)
		switch {
		case r == utf8.RuneError && size == 1:
			out.WriteString(`\ufffd`)
		case r >= 0x7f && r <= 0x9f, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
			fmt.Fprintf(&out, `\u%04x`, r)
		default:
			out.Write(data[:size])
		}
		data = data[size:]
	}
	return out.Bytes()
}
