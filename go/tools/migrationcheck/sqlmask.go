package main

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// errUnclosed is raised when the masker cannot tell where a string, comment or identifier ends. The file is then reported,
// never skipped: a file that cannot be read is a problem, not a pass.
var errUnclosed = errors.New("unclosed construct")

var dollarTag = regexp.MustCompile(`^\$(?:[A-Za-z_]\w*)?\$`)

// stringEnd returns the end offset of the string literal that starts at i. A doubled single quote is an escaped quote, and
// so is a backslash sequence in an E-string.
func stringEnd(sql string, i int) (int, error) {
	escapes := i > 0 && (sql[i-1] == 'e' || sql[i-1] == 'E') && (i < 2 || !isWordByte(sql[i-2]))
	for j := i + 1; j < len(sql); j++ {
		switch {
		case escapes && sql[j] == '\\':
			j++
		case sql[j] != '\'':
		case j+1 < len(sql) && sql[j+1] == '\'':
			j++
		default:
			return j + 1, nil
		}
	}
	return 0, fmt.Errorf("%w: string literal", errUnclosed)
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// quotedEnd returns the end offset of the quoted identifier that starts at i; a doubled double quote is an escaped quote.
func quotedEnd(sql string, i int) (int, error) {
	for j := i + 1; j < len(sql); j++ {
		if sql[j] != '"' {
			continue
		}
		if j+1 < len(sql) && sql[j+1] == '"' {
			j++
			continue
		}
		return j + 1, nil
	}
	return 0, fmt.Errorf("%w: quoted identifier", errUnclosed)
}

// blankableEnd returns the end offset of the comment, string literal or dollar-quoted body that starts at i; ok is false
// when none starts there.
func blankableEnd(sql string, i int) (end int, ok bool, err error) {
	rest := sql[i:]
	switch {
	case strings.HasPrefix(rest, "--"):
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			return i + nl, true, nil
		}
		return len(sql), true, nil
	case strings.HasPrefix(rest, "/*"):
		j := strings.Index(rest[2:], "*/")
		if j < 0 {
			return 0, false, fmt.Errorf("%w: block comment", errUnclosed)
		}
		return i + 2 + j + 2, true, nil
	case sql[i] == '\'':
		end, err = stringEnd(sql, i)
		return end, true, err
	}
	tag := dollarTag.FindString(rest)
	if tag == "" {
		return 0, false, nil
	}
	j := strings.Index(rest[len(tag):], tag)
	if j < 0 {
		return 0, false, fmt.Errorf("%w: dollar quote %s", errUnclosed, tag)
	}
	return i + len(tag) + j + len(tag), true, nil
}

// blankNonNewlines replaces every character but a newline with a space, so offsets and line numbers still map to the source.
func blankNonNewlines(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' {
			return r
		}
		return ' '
	}, s)
}

// mask replaces comments, string literals and dollar-quoted bodies with spaces (newlines kept), so keywords are matched on
// real top-level SQL only. Quoted identifiers are kept. It also returns the 1-based lines that start a `--` comment.
func mask(sql string) (string, map[int]bool, error) {
	var out strings.Builder
	commentLines := map[int]bool{}
	line := 1
	for i := 0; i < len(sql); {
		to, blank, err := nextToken(sql, i)
		if err != nil {
			return "", nil, err
		}
		chunk := sql[i:to]
		if blank {
			if strings.HasPrefix(chunk, "--") {
				commentLines[line] = true
			}
			out.WriteString(blankNonNewlines(chunk))
		} else {
			out.WriteString(chunk)
		}
		line += strings.Count(chunk, "\n")
		i = to
	}
	return out.String(), commentLines, nil
}

// nextToken returns the end of the token at i and whether the masker blanks it. Anything that is not a comment, string or
// quoted identifier is one character that stays.
func nextToken(sql string, i int) (end int, blank bool, err error) {
	if sql[i] == '"' {
		end, err = quotedEnd(sql, i)
		return end, false, err
	}
	end, blank, err = blankableEnd(sql, i)
	if err == nil && !blank {
		end = i + 1
	}
	return end, blank, err
}

// normalizeName turns `"public"."span"` into `span` and `drizzle.__drizzle_migrations` into itself.
func normalizeName(raw string) string {
	parts := strings.Split(raw, ".")
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if strings.HasPrefix(p, `"`) && strings.HasSuffix(p, `"`) && len(p) >= 2 {
			p = strings.ReplaceAll(p[1:len(p)-1], `""`, `"`)
		} else {
			p = strings.ToLower(p)
		}
		parts[i] = p
	}
	name := parts[len(parts)-1]
	if len(parts) < 2 || parts[0] == "public" {
		return name
	}
	return parts[0] + "." + name
}
