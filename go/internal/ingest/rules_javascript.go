package ingest

import (
	"encoding/base64"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Helpers that give what JavaScript gives, because the stored bytes and the limits depend on it: lengths count
// UTF-16 code units, and JSON.stringify writes strings its own way.

// utf16Len is the `.length` of a JavaScript string. A lone surrogate (WTF-8 bytes) counts as one unit.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// utf16Prefix is `s.slice(0, units)` (cut before a character that would not fit whole).
func utf16Prefix(s string, units int) string {
	n := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if n+w > units {
			return s[:i]
		}
		n += w
	}
	return s
}

// base64Std is the standard padded base64 of data.
func base64Std(data []byte) string { return base64.StdEncoding.EncodeToString(data) }

// wellFormed is `String.prototype.isWellFormed`: no lone surrogate (WTF-8) and no byte that is not UTF-8.
func wellFormed(s string) bool { return utf8.ValidString(s) }

// jsQuote is JSON.stringify of a string.
func jsQuote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 {
			if surrogate, ok := wtf8Surrogate(s[i:]); ok {
				b.WriteString(`\u` + strconv.FormatInt(int64(surrogate), 16))
				i += 3
				continue
			}
			b.WriteString("�")
			i++
			continue
		}
		writeQuoted(&b, r)
		i += size
	}
	b.WriteByte('"')
	return b.String()
}

func writeQuoted(b *strings.Builder, r rune) {
	switch {
	case r == '"':
		b.WriteString(`\"`)
	case r == '\\':
		b.WriteString(`\\`)
	case r == '\b':
		b.WriteString(`\b`)
	case r == '\f':
		b.WriteString(`\f`)
	case r == '\n':
		b.WriteString(`\n`)
	case r == '\r':
		b.WriteString(`\r`)
	case r == '\t':
		b.WriteString(`\t`)
	case r < 0x20:
		b.WriteString(`\u00`)
		b.WriteByte("0123456789abcdef"[r>>4])
		b.WriteByte("0123456789abcdef"[r&0xF])
	default:
		b.WriteRune(r)
	}
}

// wtf8Surrogate reads the three bytes of a surrogate code unit written as WTF-8.
func wtf8Surrogate(s string) (rune, bool) {
	if len(s) < 3 || s[0] != 0xED || s[1] < 0xA0 || s[1] > 0xBF || s[2] < 0x80 || s[2] > 0xBF {
		return 0, false
	}
	return rune(0xD000) | rune(s[1]&0x3F)<<6 | rune(s[2]&0x3F), true
}

func itoa(i int) string { return strconv.Itoa(i) }

func bigInt(n int64) *big.Int { return big.NewInt(n) }
