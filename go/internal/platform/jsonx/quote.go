package jsonx

import "strings"

const hexDigits = "0123456789abcdef"

// WriteEscaped writes r as it appears inside a JSON string as JSON.stringify writes it: only the quote, the backslash
// and the control characters below U+0020 are escaped.
func WriteEscaped(b *strings.Builder, r rune) {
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
		b.WriteByte(hexDigits[r>>4])
		b.WriteByte(hexDigits[r&0xF])
	default:
		b.WriteRune(r)
	}
}

// WriteQuoted writes s as a JSON string, as JSON.stringify does.
func WriteQuoted(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		WriteEscaped(b, r)
	}
	b.WriteByte('"')
}
