package cli

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
)

const (
	// maxColumns and maxCell keep a table readable: the number of its columns and the characters of a cell.
	maxColumns = 8
	maxCell    = 40

	noValue = "-"
	indent  = "  "
)

// rendering is an answer as text for a person.
type rendering struct {
	text string
	// omitted are the fields of the items that the table leaves out.
	omitted []string
	// emptyList is set for a list with no item; the text then has only the other fields of its answer.
	emptyList bool
}

// render writes a list as a table or as blocks, under the other fields of its answer, and anything else as lines of
// fields. paged is set for an operation that takes pages: no other answer is read as a page. shape is what the operation
// declares of its list.
func render(answer any, paged bool, shape api.TextOutput) rendering {
	declared := len(shape.Fields) > 0
	if items, ok := answer.([]any); ok {
		return list(items, shape)
	}
	root, ok := answer.(object)
	if !ok {
		return rendering{text: joinLines(lines(answer))}
	}
	p, ok := listOf(root, paged, declared)
	if !ok {
		return rendering{text: joinLines(lines(root))}
	}
	out := list(p.items(root), shape)
	// The other fields are kept even with no item: they can say why the list is empty.
	above := joinLines(lines(without(root, p)))
	if above != "" && out.text != "" {
		above += "\n"
	}
	out.text = above + out.text
	return out
}

// listOf is the list an answer is about: the one of a page, its items, or the only array of a flat answer. An answer
// with other objects is a record that holds a list, and is shown whole, unless the operation declared the fields of
// that list.
func listOf(root object, paged, declared bool) (page, bool) {
	if paged {
		if p, ok := findPage(root); ok && p.list != "" {
			return p, true
		}
	}
	name, ok := listField(root)
	if !ok {
		return page{}, false
	}
	p := page{list: name}
	if name == fieldItems || declared {
		return p, true
	}
	nested := slices.ContainsFunc(root, func(m member) bool { _, is := m.value.(object); return is })
	items := p.items(root)
	// An empty array beside other fields may be a detail of the answer, not its result: it is shown as a field.
	return p, !nested && allObjects(items) && (len(items) > 0 || len(root) == 1)
}

// without is a copy of o with no list of p and, for a page, no cursors beside it; an object left empty goes too.
func without(o object, p page) object {
	out := object{}
	for _, m := range o {
		if len(p.path) == 0 {
			cursor := slices.Contains(forwardCursors, m.key) || slices.Contains(backwardCursors, m.key)
			if m.key == p.list || (p.cursor != "" && cursor) {
				continue
			}
		} else if child, ok := m.value.(object); ok && m.key == p.path[0] {
			rest := without(child, page{path: p.path[1:], list: p.list, cursor: p.cursor})
			if len(rest) == 0 {
				continue
			}
			m.value = rest
		}
		out = append(out, m)
	}
	return out
}

func allObjects(items []any) bool {
	return !slices.ContainsFunc(items, func(item any) bool { _, ok := item.(object); return !ok })
}

// list is the items as the operation declares them, or else as the table of the fields they have.
func list(items []any, shape api.TextOutput) rendering {
	if len(shape.Fields) == 0 || len(items) == 0 || !allObjects(items) {
		return table(items)
	}
	// The fields of which nothing is shown are named.
	shown := make([]string, len(shape.Fields))
	for i, path := range shape.Fields {
		shown[i], _, _ = strings.Cut(path, ".")
	}
	var omitted []string
	fields, _ := fieldsOf(items)
	for _, field := range fields {
		if !slices.Contains(shown, field) {
			omitted = append(omitted, oneLine(field))
		}
	}
	write := grid
	if shape.Layout == api.LayoutBlocks {
		write = blocks
	}
	return rendering{text: write(items, shape.Fields), omitted: omitted}
}

// table is one row per item, with the fields that hold plain values as columns. Items with no such field are listed.
func table(items []any) rendering {
	if len(items) == 0 {
		return rendering{emptyList: true}
	}
	columns, omitted := columnsOf(items)
	if len(columns) == 0 || !allObjects(items) {
		return rendering{text: joinLines(lines(items))}
	}
	return rendering{text: grid(items, columns), omitted: omitted}
}

// grid is a header and one row per item, with a column per path.
func grid(items []any, columns []string) string {
	var text strings.Builder
	w := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	writeRow := func(cells []string) { _, _ = w.Write([]byte(strings.Join(cells, "\t") + "\n")) }
	header := make([]string, len(columns))
	for i, column := range columns {
		header[i] = oneLine(column)
	}
	writeRow(header)
	for _, item := range items {
		cells := make([]string, len(columns))
		for i, column := range columns {
			cells[i] = cell(column, valueAt(item, column))
		}
		writeRow(cells)
	}
	_ = w.Flush() // a strings.Builder takes every write
	return text.String()
}

// blocks is one block per item, separated by an empty line: a field per line, and a long text whole below its name.
func blocks(items []any, fields []string) string {
	var out []string
	for i, item := range items {
		if i > 0 {
			out = append(out, "")
		}
		for _, field := range fields {
			value := valueAt(item, field)
			out = append(out, fieldLines(oneLine(field)+partial(value), blockValue(value))...)
		}
	}
	return joinLines(out)
}

// partial is what a block writes beside the name of a recorded text that it shows and that is not whole.
func partial(value any) string {
	v, _ := value.(object)
	if text, _ := v.get("text").(string); text == "" {
		return ""
	}
	switch {
	case v.get("state") == "truncated":
		return " (truncated)"
	case v.get("cut") == true:
		return " (cut)"
	}
	return ""
}

// blockValue is a value as a block shows it: a recorded text is its text, or why there is none (its state), and a list
// of plain values is on one line.
func blockValue(value any) any {
	switch v := value.(type) {
	case object:
		state, hasState := v.get("state").(string)
		if !hasState || !v.has("text") {
			return v
		}
		if text, ok := v.get("text").(string); ok && text != "" {
			return text
		}
		return state
	case []any:
		return plain(v)
	}
	return value
}

// valueAt follows a path of fields from an item, nil when it leads nowhere.
func valueAt(item any, path string) any {
	for name := range strings.SplitSeq(path, ".") {
		row, _ := item.(object)
		item = row.get(name)
	}
	return item
}

// plain is a value as text; a list of plain values is joined.
func plain(value any) string {
	items, ok := value.([]any)
	if !ok {
		return scalar(value)
	}
	texts := make([]string, len(items))
	for i, item := range items {
		switch item.(type) {
		case object, []any:
			return noValue
		}
		texts[i] = scalar(item)
	}
	if len(texts) == 0 {
		return noValue
	}
	return strings.Join(texts, ", ")
}

// columnsOf splits the fields of the items into the columns, id and name first, and those left out.
func columnsOf(items []any) (columns, omitted []string) {
	fields, nested := fieldsOf(items)
	rank := func(field string) int {
		switch field {
		case "id":
			return 0
		case "name":
			return 1
		}
		return 2
	}
	slices.SortStableFunc(fields, func(a, b string) int { return rank(a) - rank(b) })
	for _, field := range fields {
		if !nested[field] && len(columns) < maxColumns {
			columns = append(columns, field)
		} else {
			omitted = append(omitted, oneLine(field))
		}
	}
	return columns, omitted
}

// fieldsOf are the fields of the items in the order the API sends them, and those that hold a list or an object.
func fieldsOf(items []any) (fields []string, nested map[string]bool) {
	nested = map[string]bool{}
	for _, item := range items {
		row, _ := item.(object)
		for _, m := range row {
			if !slices.Contains(fields, m.key) {
				fields = append(fields, m.key)
			}
			switch m.value.(type) {
			case object, []any:
				nested[m.key] = true
			}
		}
	}
	return fields, nested
}

// identifier is true for a field that names something: the next command, or a comparison, takes it whole.
func identifier(field string) bool {
	return field == "id" || field == "ref" || field == "hash" ||
		strings.HasSuffix(field, "Id") || strings.HasSuffix(field, "Ref") || strings.HasSuffix(field, "Hash")
}

// cell is a value on one line, cut when it is long. An identifier is never cut: it is what the next command takes.
func cell(column string, value any) string {
	text := oneLine(plain(value))
	if identifier(column[strings.LastIndex(column, ".")+1:]) {
		return text
	}
	return cut(text, maxCell)
}

// cut is text with at most limit characters, the last one saying that there was more.
func cut(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return string([]rune(text)[:limit-1]) + "…"
}

func oneLine(text string) string {
	return strings.NewReplacer("\n", " ", "\t", " ").Replace(clean(text))
}

// scalar is a plain value as text.
func scalar(value any) string {
	switch v := value.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	case bool:
		return strconv.FormatBool(v)
	}
	return noValue
}

// lines writes a value as indented lines: a field per line, nested ones below their name.
func lines(value any) []string {
	switch v := value.(type) {
	case object:
		var out []string
		for _, m := range v {
			out = append(out, fieldLines(oneLine(m.key), m.value)...)
		}
		return out
	case []any:
		var out []string
		for _, item := range v {
			for i, line := range itemLines(item) {
				prefix := indent
				if i == 0 {
					prefix = "- "
				}
				out = append(out, prefix+line)
			}
		}
		return out
	}
	return strings.Split(strings.TrimRight(clean(scalar(value)), "\n"), "\n")
}

// itemLines are the lines of an item of a list; an empty one still has its line.
func itemLines(item any) []string {
	switch v := item.(type) {
	case object:
		if len(v) == 0 {
			return []string{"{}"}
		}
	case []any:
		if len(v) == 0 {
			return []string{"[]"}
		}
	}
	return lines(item)
}

// fieldLines is a field: on the line of its name, or below it when it is nested or has several lines.
func fieldLines(name string, value any) []string {
	switch v := value.(type) {
	case object:
		if len(v) == 0 {
			return []string{name + ": {}"}
		}
	case []any:
		if len(v) == 0 {
			return []string{name + ": []"}
		}
	default:
		if text := lines(value); len(text) == 1 {
			return []string{strings.TrimRight(name+": "+text[0], " ")}
		}
	}
	out := []string{name + ":"}
	for _, line := range lines(value) {
		if line != "" {
			line = indent + line
		}
		out = append(out, line)
	}
	return out
}

func joinLines(text []string) string {
	if len(text) == 0 {
		return ""
	}
	return strings.Join(text, "\n") + "\n"
}
