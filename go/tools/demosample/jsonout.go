package main

import (
	"bytes"
	"strconv"
)

// node is a JSON value with a fixed key order, written like JavaScript's JSON.stringify: compact, keys in
// insertion order, numbers in the shortest form that round-trips, only quotes, backslashes and control
// characters escaped.
type node interface {
	write(buf *bytes.Buffer)
}

// field is one key of an object.
type field struct {
	key string
	val node
}

type object []field

type array []node

type str string

// raw is a literal that is written as it is: a number, true or false.
type raw string

func (o object) write(buf *bytes.Buffer) {
	buf.WriteByte('{')
	for i, f := range o {
		if i > 0 {
			buf.WriteByte(',')
		}
		writeString(buf, f.key)
		buf.WriteByte(':')
		f.val.write(buf)
	}
	buf.WriteByte('}')
}

func (a array) write(buf *bytes.Buffer) {
	buf.WriteByte('[')
	for i, item := range a {
		if i > 0 {
			buf.WriteByte(',')
		}
		item.write(buf)
	}
	buf.WriteByte(']')
}

func (s str) write(buf *bytes.Buffer) {
	writeString(buf, string(s))
}

func (r raw) write(buf *bytes.Buffer) {
	buf.WriteString(string(r))
}

// number is the JSON form of a double. The sample only holds values that JavaScript prints without an exponent.
func number(f float64) raw {
	return raw(strconv.FormatFloat(f, 'f', -1, 64))
}

func boolean(b bool) raw {
	return raw(strconv.FormatBool(b))
}

// encode returns the compact JSON text of n.
func encode(n node) string {
	var buf bytes.Buffer
	n.write(&buf)
	return buf.String()
}

const hexDigits = "0123456789abcdef"

func writeString(buf *bytes.Buffer, s string) {
	buf.WriteByte('"')
	for _, r := range s {
		writeRune(buf, r)
	}
	buf.WriteByte('"')
}

func writeRune(buf *bytes.Buffer, r rune) {
	switch r {
	case '"':
		buf.WriteString(`\"`)
	case '\\':
		buf.WriteString(`\\`)
	case '\b':
		buf.WriteString(`\b`)
	case '\f':
		buf.WriteString(`\f`)
	case '\n':
		buf.WriteString(`\n`)
	case '\r':
		buf.WriteString(`\r`)
	case '\t':
		buf.WriteString(`\t`)
	default:
		if r < 0x20 {
			buf.WriteString(`\u00`)
			buf.WriteByte(hexDigits[r>>4])
			buf.WriteByte(hexDigits[r&0xf])
			return
		}
		buf.WriteRune(r)
	}
}
