package main

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
)

// The human-names check for SQL: the names a query gives (CTEs and aliases) must not carry a taxonomy code or a
// trailing digit that numbers a variant. The Go side is the humannames analyzer (tools/layers).

var (
	sqlLineComment  = regexp.MustCompile(`--[^\n]*`)
	sqlBlockComment = regexp.MustCompile(`(?s)/\*.*?\*/`)
	sqlString       = regexp.MustCompile(`'(?:[^']|'')*'`)
	// sqlAlias finds the name after AS: a CTE name, a column or table alias, or a cast target.
	sqlAlias = regexp.MustCompile(`(?i)\bAS\s+"?([A-Za-z_][A-Za-z0-9_]*)"?`)
	// sqlCTE finds the name of a CTE, which stands before its AS: `calls0 AS (`.
	sqlCTE = regexp.MustCompile(`(?i)\b([A-Za-z_][A-Za-z0-9_]*)\s+AS\s+(?:(?:NOT\s+)?MATERIALIZED\s+)?\(`)
	// sqlQueryName finds the sqlc query names, which become Go function names.
	sqlQueryName = regexp.MustCompile(`(?m)^--\s*name:\s*([A-Za-z_][A-Za-z0-9_]*)`)
	// sqlTableAlias finds an alias written without AS after FROM or JOIN: `from span s1`.
	sqlTableAlias = regexp.MustCompile(`(?i)\b(?:FROM|JOIN)\s+[A-Za-z_][\w.]*\s+([A-Za-z_][A-Za-z0-9_]*)`)
	sqlCodeWord   = regexp.MustCompile(`^[SCMNscmn][0-9]{1,2}$`)
	sqlDigitTail  = regexp.MustCompile(`[A-Za-z_][0-9]+$`)
	// sqlRealTerm are names that end in digits for a reason: types and algorithms.
	sqlRealTerm = regexp.MustCompile(`(?i)^(int[248]|float[48]|sha[0-9]+|md5|utf8|base64|(u?int|float)[0-9]+|[a-z]*(256|512|384))$`)
	sqlKeywords = map[string]bool{
		"where": true, "on": true, "left": true, "right": true, "inner": true, "outer": true, "full": true, "cross": true,
		"join": true, "using": true, "group": true, "order": true, "limit": true, "offset": true, "union": true,
		"lateral": true, "natural": true, "returning": true, "set": true, "values": true, "select": true, "having": true,
		"window": true, "for": true, "except": true, "intersect": true, "fetch": true, "tablesample": true,
	}
)

// humanSQLProblems reports the CTE names and aliases of the hand-written query files that carry a code or a trailing digit.
func humanSQLProblems(fsys fs.FS) ([]string, error) {
	var problems []string
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name != "." && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || d.Name() == "bin") {
				return fs.SkipDir
			}
			return nil
		}
		base := path.Base(name)
		if !strings.HasSuffix(base, ".sql") || !strings.HasPrefix(base, "queries") {
			return nil
		}
		body, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		problems = append(problems, humanSQLFile(name, string(body))...)
		return nil
	})
	return problems, err
}

// humanSQLFile checks the names of one SQL file.
func humanSQLFile(name, body string) []string {
	var out []string
	for _, m := range sqlQueryName.FindAllStringSubmatchIndex(body, -1) {
		if why := sqlNameProblem(body[m[2]:m[3]]); why != "" {
			out = append(out, fmt.Sprintf("%s:%d: SQL query name %q %s", name, 1+strings.Count(body[:m[2]], "\n"), body[m[2]:m[3]], why))
		}
	}
	clean := blank(sqlBlockComment, blank(sqlLineComment, body))
	clean = blank(sqlString, clean)
	seen := map[string]bool{}
	for _, re := range []*regexp.Regexp{sqlAlias, sqlCTE, sqlTableAlias} {
		for _, m := range re.FindAllStringSubmatchIndex(clean, -1) {
			alias := clean[m[2]:m[3]]
			if sqlKeywords[strings.ToLower(alias)] {
				continue
			}
			why := sqlNameProblem(alias)
			if why == "" {
				continue
			}
			line := 1 + strings.Count(clean[:m[2]], "\n")
			key := fmt.Sprintf("%d:%s", line, alias)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, fmt.Sprintf("%s:%d: SQL name %q %s", name, line, alias, why))
		}
	}
	sort.Strings(out)
	return out
}

// blank replaces each match with spaces of the same length (newlines stay), so line numbers do not move.
func blank(re *regexp.Regexp, s string) string {
	return re.ReplaceAllStringFunc(s, func(m string) string {
		return strings.Map(func(r rune) rune {
			if r == '\n' {
				return r
			}
			return ' '
		}, m)
	})
}

// sqlNameProblem returns why a SQL name is not human, or "".
func sqlNameProblem(name string) string {
	for _, w := range splitWords(name) {
		if sqlCodeWord.MatchString(w) && strings.ToLower(w) != "s3" {
			return fmt.Sprintf("has the taxonomy code %q: name the concept", w)
		}
	}
	if sqlDigitTail.MatchString(name) && !sqlRealTerm.MatchString(name) {
		return "ends in a digit that numbers a variant: say what differs"
	}
	return ""
}

// splitWords splits a name on underscores and case changes, as the Go analyzer does.
func splitWords(name string) []string {
	var words []string
	for part := range strings.SplitSeq(name, "_") {
		runes := []rune(part)
		start := 0
		for i := 1; i < len(runes); i++ {
			prev, cur := runes[i-1], runes[i]
			isUpper := cur >= 'A' && cur <= 'Z'
			prevLowerOrDigit := (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9')
			if isUpper && prevLowerOrDigit {
				words = append(words, string(runes[start:i]))
				start = i
			}
		}
		if start < len(runes) {
			words = append(words, string(runes[start:]))
		}
	}
	return words
}
