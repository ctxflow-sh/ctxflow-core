package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// bigTables are the tables that are big in production: an index on them must be built CONCURRENTLY. `span_*` matches by prefix.
var bigTables = []string{"evidence_event", "span", "end_user_trace"}

// writeGuardedTables are the ledger and control tables that no migration may write to without an annotation: the
// append-only ledger (`evidence_event`, its chain head, chain floor and chain scanner state) and the projection cursor.
var writeGuardedTables = []string{"evidence_event", "evidence_chain_head", "evidence_chain_floor", "span_rebuild_cursor"}

// A rule is the name of a check; an annotation waives one rule for the statement below it.
type rule string

const (
	ruleIndex       rule = "non-concurrent-index"
	ruleDestructive rule = "destructive"
	ruleLedgerWrite rule = "ledger-write"
)

var allRules = []rule{ruleIndex, ruleDestructive, ruleLedgerWrite}

func isRule(s string) bool { return slices.Contains(allRules, rule(s)) }

const (
	ident = `(?:"(?:[^"]|"")+"|[A-Za-z_]\w*)`
	qname = ident + `(?:\s*\.\s*` + ident + `)?`
)

var (
	// A plain CREATE TABLE only: with IF NOT EXISTS the table may already exist (and be big).
	createTableRE = regexp.MustCompile(`(?i)\bcreate\s+(?:(?:global\s+|local\s+)?(?:temp|temporary)\s+|unlogged\s+)?table\s+(if\s+not\s+exists\s+)?(` + qname + `)`)
	createIndexRE = regexp.MustCompile(`(?i)^create\s+(?:unique\s+)?index\s+(concurrently\s+)?(?:if\s+not\s+exists\s+)?(?:` + ident + `\s+)?on\s+(?:only\s+)?(` + qname + `)`)
	alterTableRE  = regexp.MustCompile(`(?i)^alter\s+table\s+(?:if\s+exists\s+)?(?:only\s+)?(` + qname + `)`)
	addKeyRE      = regexp.MustCompile(`(?i)\badd\s+(?:constraint\s+` + ident + `\s+)?(?:unique|primary\s+key)\b`)
	addColumnRE   = regexp.MustCompile(`(?i)^\s*add\s+(\w*)`)
	inlineKeyRE   = regexp.MustCompile(`(?i)\b(?:unique|primary\s+key)\b`)
	usingIndexRE  = regexp.MustCompile(`(?i)\busing\s+index\b`)
	dropRE        = regexp.MustCompile(`(?i)\bdrop\s+(\w+|\S)`)
	renameRE      = regexp.MustCompile(`(?i)\brename\b(\s+constraint\b)?`)
	dropTableRE   = regexp.MustCompile(`(?i)^drop\s+table\b`)
	updateRE      = regexp.MustCompile(`(?i)\bupdate\s+(?:only\s+)?(` + qname + `)`)
	deleteRE      = regexp.MustCompile(`(?i)\bdelete\s+from\s+(?:only\s+)?(` + qname + `)`)
	insertRE      = regexp.MustCompile(`(?i)\binsert\s+into\s+(` + qname + `)`)
	truncateRE    = regexp.MustCompile(`(?i)^truncate\s+(?:table\s+)?`)
	truncateEndRE = regexp.MustCompile(`(?i)\b(?:restart|continue|cascade|restrict)\b`)
	doUpdateRE    = regexp.MustCompile(`(?i)\bdo\s+update\b`)
	withRE        = regexp.MustCompile(`(?i)^with\b`)
	annotationRE  = regexp.MustCompile(`^\s*--\s*migration-check:(.*)$`)
	allowRE       = regexp.MustCompile(`^allow\s+(\S+)`)
	concurrentRE  = regexp.MustCompile(`(?i)\bconcurrently\b`)
	noTxRE        = regexp.MustCompile(`(?i)^\s*--\s*\+goose\s+no\s+transaction\b`)
	// The statements a CONCURRENTLY migration may hold: they cannot run in a transaction, and nothing else may share the file.
	concurrentFileRE = []*regexp.Regexp{
		regexp.MustCompile(`(?i)^create\s+(?:unique\s+)?index\s+concurrently\b`),
		regexp.MustCompile(`(?i)^drop\s+index\s+concurrently\b`),
		regexp.MustCompile(`(?i)^reindex\b.*\bconcurrently\b`),
		regexp.MustCompile(`(?i)^alter\s+table\b.*\badd\s+constraint\b.*\busing\s+index\b`),
	}
	spaceRE = regexp.MustCompile(`\s+`)
)

// statement is one top-level SQL statement of a file.
type statement struct {
	text string // masked and with its whitespace collapsed
	line int    // 1-based line of its first token
	// allowed holds the rules waived by the annotations directly above it, with the line of each annotation.
	allowed map[rule]int
}

// violation is a broken rule in one statement; rule is the annotation that would waive it.
type violation struct {
	rule    rule
	message string
}

// annotations are the parsed `-- migration-check:` lines of a file.
type annotations struct {
	byLine map[int]rule // the rule of each valid annotation line
	lines  map[int]bool // every annotation line, valid or not
}

// parseAnnotations reads the annotations of a file; commentLines are the lines that start a real `--` comment.
func parseAnnotations(name string, lines []string, commentLines map[int]bool) (annotations, []string) {
	a := annotations{byLine: map[int]rule{}, lines: map[int]bool{}}
	var problems []string
	for i, l := range lines {
		if !commentLines[i+1] {
			continue
		}
		m := annotationRE.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		a.lines[i+1] = true
		r, problem := parseAnnotation(strings.TrimSpace(m[1]))
		if problem != "" {
			problems = append(problems, fmt.Sprintf("%s:%d: %s", name, i+1, problem))
			continue
		}
		a.byLine[i+1] = r
	}
	return a, problems
}

// parseAnnotation parses `allow <rule> -- <reason>` and returns the problem, if any.
func parseAnnotation(body string) (rule, string) {
	m := allowRE.FindStringSubmatch(body)
	if m == nil {
		return "", `malformed annotation, expected "-- migration-check: allow <rule> -- <reason>".`
	}
	tail := strings.TrimSpace(body[len(m[0]):])
	reason := ""
	if strings.HasPrefix(tail, "--") {
		reason = strings.TrimSpace(tail[2:])
	}
	switch {
	case !isRule(m[1]):
		return "", fmt.Sprintf("unknown rule %q (use %s).", m[1], joinRules())
	case reason == "":
		return "", fmt.Sprintf("annotation %q needs a reason.", m[1])
	}
	return rule(m[1]), ""
}

func joinRules() string {
	names := make([]string, len(allRules))
	for i, r := range allRules {
		names[i] = string(r)
	}
	return strings.Join(names, ", ")
}

// above returns the annotations in the unbroken run of annotation lines right above line.
func (a annotations) above(line int) map[rule]int {
	allowed := map[rule]int{}
	for l := line - 1; a.lines[l]; l-- {
		if r, ok := a.byLine[l]; ok {
			allowed[r] = l
		}
	}
	return allowed
}

// splitStatements splits the masked text on `;`. An annotation covers only the first statement that starts on the line below it.
func splitStatements(masked string, a annotations) []statement {
	var out []statement
	start, prevLine := 0, 0
	flush := func(end int) {
		raw := masked[start:end]
		lead := len(raw) - len(strings.TrimLeft(raw, " \t\r\n"))
		text := spaceRE.ReplaceAllString(strings.TrimSpace(raw), " ")
		if text != "" {
			line := strings.Count(masked[:start+lead], "\n") + 1
			allowed := map[rule]int{}
			if line != prevLine {
				allowed = a.above(line)
			}
			out = append(out, statement{text: text, line: line, allowed: allowed})
			prevLine = line
		}
		start = end + 1
	}
	for i := 0; i < len(masked); i++ {
		if masked[i] == ';' {
			flush(i)
		}
	}
	if start <= len(masked) {
		flush(len(masked))
	}
	return out
}

func isBigTable(table string) bool {
	return slices.Contains(bigTables, table) || strings.HasPrefix(table, "span_")
}

// buildsBlockingIndex reports whether one ALTER TABLE action adds a UNIQUE or PRIMARY KEY constraint (or column) without USING INDEX.
func buildsBlockingIndex(action string) bool {
	if usingIndexRE.MatchString(action) {
		return false
	}
	if addKeyRE.MatchString(action) {
		return true
	}
	m := addColumnRE.FindStringSubmatch(action)
	if m == nil {
		return false
	}
	switch strings.ToLower(m[1]) {
	case "constraint", "unique", "primary", "foreign", "check", "exclude":
		return false
	}
	return inlineKeyRE.MatchString(action)
}

// alterBody returns the text of an ALTER TABLE statement after the table name, or "" for any other statement.
func alterBody(text string) string {
	if m := alterTableRE.FindString(text); m != "" {
		return text[len(m):]
	}
	return ""
}

// indexViolations is the index rule: a non-concurrent index (or a UNIQUE / PRIMARY KEY constraint that builds one) on a big table.
func indexViolations(st statement, created map[string]bool) []violation {
	index := createIndexRE.FindStringSubmatch(st.text)
	alter := alterTableRE.FindStringSubmatch(st.text)
	var table string
	switch {
	case index != nil:
		table = normalizeName(index[2])
	case alter != nil:
		table = normalizeName(alter[1])
	}
	if table == "" || !isBigTable(table) || created[table] {
		return nil
	}
	if index != nil && index[1] == "" {
		return []violation{{ruleIndex, fmt.Sprintf("CREATE INDEX on %q must use CONCURRENTLY (or annotate %q with a reason).", table, ruleIndex)}}
	}
	if slices.ContainsFunc(strings.Split(alterBody(st.text), ","), buildsBlockingIndex) {
		return []violation{{ruleIndex, fmt.Sprintf("ADD UNIQUE / PRIMARY KEY (also on a new column) on %q builds a blocking index: create the index CONCURRENTLY first and add the constraint USING INDEX (or annotate %q with a reason).", table, ruleIndex)}}
	}
	return nil
}

// dropsColumn reports whether an ALTER TABLE body drops a column, with or without the word COLUMN.
func dropsColumn(body string) bool {
	for _, m := range dropRE.FindAllStringSubmatch(body, -1) {
		switch strings.ToLower(m[1]) {
		case "constraint", "default", "not", "expression", "identity":
		default:
			return true
		}
	}
	return false
}

// renames reports whether an ALTER TABLE body renames anything but a constraint.
func renames(body string) bool {
	for _, m := range renameRE.FindAllStringSubmatch(body, -1) {
		if m[1] == "" {
			return true
		}
	}
	return false
}

// destructiveViolations is the destructive rule: DROP TABLE, DROP COLUMN and RENAME.
func destructiveViolations(st statement) []violation {
	var out []violation
	if dropTableRE.MatchString(st.text) {
		out = append(out, violation{ruleDestructive, `DROP TABLE needs a "destructive" annotation.`})
	}
	body := alterBody(st.text)
	if dropsColumn(body) {
		out = append(out, violation{ruleDestructive, `DROP COLUMN needs a "destructive" annotation.`})
	}
	if renames(body) {
		out = append(out, violation{ruleDestructive, `RENAME needs a "destructive" annotation.`})
	}
	return out
}

// truncatedTables lists the tables of a TRUNCATE statement.
func truncatedTables(text string) []string {
	loc := truncateRE.FindStringIndex(text)
	if loc == nil {
		return nil
	}
	list := truncateEndRE.Split(text[loc[1]:], 2)[0]
	var tables []string
	for t := range strings.SplitSeq(list, ",") {
		t = strings.TrimSpace(t)
		if len(t) > 5 && strings.EqualFold(t[:5], "only ") {
			t = strings.TrimSpace(t[5:])
		}
		tables = append(tables, t)
	}
	return tables
}

// writtenTables lists the tables a top-level statement writes to. A statement that starts with WITH is scanned whole (writing CTEs).
func writtenTables(text string) []string {
	tables := truncatedTables(text)
	upsert := doUpdateRE.MatchString(text)
	scanAll := withRE.MatchString(text)
	for _, re := range []*regexp.Regexp{updateRE, deleteRE, insertRE} {
		for _, m := range re.FindAllStringSubmatchIndex(text, -1) {
			if (scanAll || m[0] == 0) && (re != insertRE || upsert) {
				tables = append(tables, text[m[2]:m[3]])
			}
		}
	}
	var out []string
	for _, t := range tables {
		if t != "" {
			out = append(out, normalizeName(t))
		}
	}
	return out
}

// writeViolations is the ledger-write rule: a write to a guarded table.
func writeViolations(st statement) []violation {
	var out []violation
	for _, t := range writtenTables(st.text) {
		if slices.Contains(writeGuardedTables, t) {
			out = append(out, violation{ruleLedgerWrite, fmt.Sprintf("write to %q needs a %q annotation.", t, ruleLedgerWrite)})
		}
	}
	return out
}

// concurrentFileProblems checks a migration that contains CONCURRENTLY. It runs outside a transaction (so it needs goose's
// `-- +goose NO TRANSACTION`) and may hold only the index statements. No annotation waives this.
func concurrentFileProblems(name, source, masked string, statements []statement) []string {
	if !concurrentRE.MatchString(masked) {
		return nil
	}
	var problems []string
	if !slices.ContainsFunc(strings.Split(source, "\n"), noTxRE.MatchString) {
		problems = append(problems, name+": a migration with CONCURRENTLY needs the directive `-- +goose NO TRANSACTION`.")
	}
	for _, st := range statements {
		if !slices.ContainsFunc(concurrentFileRE, func(re *regexp.Regexp) bool { return re.MatchString(st.text) }) {
			problems = append(problems, fmt.Sprintf("%s:%d: a migration with CONCURRENTLY runs outside a transaction and may hold only CREATE INDEX CONCURRENTLY, DROP INDEX CONCURRENTLY, REINDEX CONCURRENTLY and ADD CONSTRAINT ... USING INDEX; move this statement to its own migration.", name, st.line))
		}
	}
	return problems
}

// createdTables are the tables a file creates with a plain CREATE TABLE (they are empty, so an index on them is free).
func createdTables(masked string) map[string]bool {
	created := map[string]bool{}
	for _, m := range createTableRE.FindAllStringSubmatch(masked, -1) {
		if m[1] == "" {
			created[normalizeName(m[2])] = true
		}
	}
	return created
}

// findRuleProblems returns the problems of one migration against the rules and the annotation syntax (CRLF is read as LF).
func findRuleProblems(name, source string) []string {
	sql := strings.ReplaceAll(source, "\r\n", "\n")
	masked, commentLines, err := mask(sql)
	if err != nil {
		return []string{fmt.Sprintf("%s: cannot parse the file (%v).", name, err)}
	}
	ann, problems := parseAnnotations(name, strings.Split(sql, "\n"), commentLines)
	created := createdTables(masked)
	statements := splitStatements(masked, ann)
	problems = append(problems, concurrentFileProblems(name, sql, masked, statements)...)
	used := map[int]bool{}
	for _, st := range statements {
		for _, v := range stmtViolations(st, created) {
			at, ok := st.allowed[v.rule]
			if !ok {
				problems = append(problems, fmt.Sprintf("%s:%d: %s", name, st.line, v.message))
				continue
			}
			used[at] = true
		}
	}
	return append(problems, unusedAnnotations(name, ann, used)...)
}

func stmtViolations(st statement, created map[string]bool) []violation {
	out := indexViolations(st, created)
	out = append(out, destructiveViolations(st)...)
	return append(out, writeViolations(st)...)
}

// unusedAnnotations reports the valid annotations that waived nothing, in line order.
func unusedAnnotations(name string, ann annotations, used map[int]bool) []string {
	var lines []int
	for line := range ann.byLine {
		if !used[line] {
			lines = append(lines, line)
		}
	}
	slices.Sort(lines)
	var out []string
	for _, line := range lines {
		out = append(out, fmt.Sprintf("%s:%d: unused annotation %q: it must be the line directly above the statement that needs it.", name, line, ann.byLine[line]))
	}
	return out
}
