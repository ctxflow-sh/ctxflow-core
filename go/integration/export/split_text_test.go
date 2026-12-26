//go:build integration

package export

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

const (
	listKey   = "gen_ai.input.messages"
	answerKey = "gen_ai.output.messages"
	// historyLength is the number of messages of the long chat: one value with many more messages than a page holds values.
	historyLength = 2500
	// textPage is the most text values one page of the export holds.
	textPage = 1000
	// shortChats is the number of spans with a split list of three messages: with them one environment has more values
	// than a page holds, so the export reads at least two pages of text and split values lie on both sides of a boundary.
	shortChats = 1200
	// sharedLength is how many messages of the long chat other spans send again.
	sharedLength = 20
	// oldCap is how many bytes of one value the old size limit kept.
	oldCap = 64 << 10
)

// textID names a value of the export: the environment and span that sent it and its key.
type textID struct{ env, span, key string }

// textValue is what the export says of a value.
type textValue struct {
	value     string
	bytes     int
	truncated bool
}

// whole is a value the export holds as it was received.
func whole(sent string) textValue { return textValue{value: sent, bytes: len(sent)} }

// splitSuite is a project with old inline rows and split values, in two environments.
type splitSuite struct {
	suite
	cred     harness.Credential
	a1, a2   harness.Tenant
	old, new map[textID]textValue
}

// TestProjectExportSplitText is "export and old rows": values stored as contents and values stored inline by an earlier
// version export in one format, each whole and once.
func TestProjectExportSplitText(t *testing.T) {
	f := &splitSuite{s: harness.StartServer(t), old: map[textID]textValue{}, new: map[textID]textValue{}}
	f.a1 = harness.SeedTenant(t, "export-split")
	f.a2 = harness.SeedEnvironment(t, f.a1, "staging")
	f.cred = harness.Credential{Cookie: harness.SeedSession(t, f.a1)}
	// The old rows first: the rewrite takes every row of its key in the environment.
	f.seedOld(t)
	f.seedSplit(t)
	t.Run("NDJSON: each split value is one text line, whole, with the fields of an inline row", f.ndjsonSplit)
	t.Run("NDJSON: old inline rows export as stored", f.ndjsonOld)
	t.Run("CSV: the text table has each value whole and once", f.csvText)
}

// span is a span of the environment env with the values as its attributes; it records them in want.
func (f *splitSuite) span(env harness.Tenant, label int, values map[string]string, want map[textID]textValue) harness.OTLPSpan {
	var attrs []harness.KeyValue
	for _, key := range slices.Sorted(maps.Keys(values)) {
		attrs = append(attrs, harness.Attribute(key, values[key]))
		want[textID{env.EnvironmentID, harness.SpanOf(label), key}] = whole(values[key])
	}
	return harness.NewSpan(harness.SpanOptions{Name: "chat", Trace: label, Span: label, Attributes: attrs})
}

func (f *splitSuite) ingestSpans(t *testing.T, env harness.Tenant, spans ...harness.OTLPSpan) {
	t.Helper()
	harness.IngestOK(t, f.s, env.Secret, harness.RequestBody("export-split", spans...))
}

// sentences is a text of more than size bytes that starts with its label and is not ASCII only.
func sentences(label string, size int) string {
	return label + " " + strings.Repeat("Some more words, café ✓. ", size/25+1)
}

// seedOld ingests one turn and rewrites its values as old inline rows: one whole, one cut at the old limit and a
// message list inline.
func (f *splitSuite) seedOld(t *testing.T) {
	t.Helper()
	sent := map[string]string{
		"output.value": sentences("OLD-WHOLE", 3000),
		"input.value":  "OLD-CUT " + strings.Repeat("Some more words. ", 5000),
		listKey:        harness.MessageList(harness.ChatMessage(t, "user", sentences("OLD-LIST", 2000))),
	}
	f.ingestSpans(t, f.a1, f.span(f.a1, 9001, sent, f.old))
	for key, value := range sent {
		keep := min(len(value), oldCap)
		harness.Equal(t, "rows written as old data of "+key,
			harness.StoreAsOld(t, f.a1.EnvironmentID, key, value, keep), []string{key})
		f.old[textID{f.a1.EnvironmentID, harness.SpanOf(9001), key}] = textValue{value: value[:keep], bytes: len(value), truncated: keep < len(value)}
	}
}

// seedSplit ingests the split values: a long chat, a long text under another key, many short chats, and messages of the
// long chat sent again by another span and in another environment.
func (f *splitSuite) seedSplit(t *testing.T) {
	t.Helper()
	history := make([]string, historyLength)
	for i := range history {
		history[i] = harness.ChatMessage(t, "user", fmt.Sprintf("message %04d of the long chat", i))
	}
	// Blanks between the elements: the one thing the storage does not keep. The value comes back without them, with
	// the size received.
	shared := "[ " + strings.Join(history[:sharedLength], ", ") + " ]"
	spans := []harness.OTLPSpan{
		f.span(f.a1, 1, map[string]string{
			listKey:        harness.MessageList(history...),
			answerKey:      harness.MessageList(harness.ChatMessage(t, "assistant", "the answer")),
			"output.value": sentences("LONG-TEXT", 5000),
			"input.value":  "a short inline text",
		}, f.new),
		f.span(f.a1, 2, map[string]string{listKey: shared}, f.new),
	}
	system := harness.ChatMessage(t, "system", "You answer shortly.")
	for i := range shortChats {
		spans = append(spans, f.span(f.a1, 0x1000+i, map[string]string{listKey: harness.MessageList(system,
			harness.ChatMessage(t, "user", fmt.Sprintf("question %d", i)),
			harness.ChatMessage(t, "assistant", fmt.Sprintf("reply %d", i)))}, f.new))
	}
	f.ingestSpans(t, f.a1, spans...)
	f.ingestSpans(t, f.a2, f.span(f.a2, 1, map[string]string{listKey: shared}, f.new))
	rebuilt := textValue{value: harness.MessageList(history[:sharedLength]...), bytes: len(shared)}
	f.new[textID{f.a1.EnvironmentID, harness.SpanOf(2), listKey}] = rebuilt
	f.new[textID{f.a2.EnvironmentID, harness.SpanOf(1), listKey}] = rebuilt

	// The values really are split and fill more than one page, or the cases below prove nothing.
	if n := harness.One[int](t, `select count(*)::int from (select distinct span_id, location, position, key
		from span_text where environment_id = $1 and content_hashes is not null) v`, f.a1.EnvironmentID); n <= textPage {
		t.Fatalf("%d split values in the environment, want more than a page of %d", n, textPage)
	}
	harness.Equal(t, "hashes of the long chat", harness.One[int](t, `select cardinality(content_hashes) from span_text
		where environment_id = $1 and span_id = $2 and key = $3 and value is null`,
		f.a1.EnvironmentID, harness.SpanOf(1), listKey), historyLength)
	harness.Equal(t, "long text is stored apart", harness.One[int](t, `select count(*)::int from span_text
		where environment_id = $1 and span_id = $2 and key = 'output.value' and value is null and cardinality(content_hashes) = 1`,
		f.a1.EnvironmentID, harness.SpanOf(1)), 1)
}

// download is the NDJSON export, checked to be a read: nothing of the tenant changes.
func (f *splitSuite) download(t *testing.T) (body string, lines []harness.ExportLine) {
	t.Helper()
	before := harness.SnapshotTenant(t, f.a1.TenantID)
	res := f.get(t, f.cred, f.a1.ProjectID, "").RequireStatus(t, http.StatusOK)
	harness.AssertUnchanged(t, f.a1.TenantID, before)
	body = string(res.Body)
	return body, harness.ParseExportLines(t, body)
}

// assertValues checks that the export has exactly one text line for each value of want, with its value, size and state.
func assertValues(t *testing.T, lines []harness.ExportLine, want map[textID]textValue) {
	t.Helper()
	got := map[textID][]harness.ExportLine{}
	for _, l := range harness.Select(lines, func(l harness.ExportLine) bool { return l.Type == "text" }) {
		id := textID{l.EnvironmentID, harness.Deref(t, l.SpanID, "span_id"), l.Key}
		got[id] = append(got[id], l)
	}
	failed := 0
	for id, w := range want {
		if problem := valueProblem(got[id], w); problem != "" {
			if failed++; failed <= 5 {
				t.Errorf("AC 1 %v: %s", id, problem)
			}
		}
	}
	if failed > 0 {
		t.Errorf("AC 1: %d of %d values are not exported whole and once", failed, len(want))
	}
}

// valueProblem says how the lines of one value differ from want, without printing a whole text.
func valueProblem(lines []harness.ExportLine, want textValue) string {
	if len(lines) != 1 {
		return fmt.Sprintf("%d text lines, want 1", len(lines))
	}
	l := lines[0]
	switch {
	case l.Value == nil:
		return fmt.Sprintf("value null, want %d bytes %.60q", len(want.value), want.value)
	case *l.Value != want.value:
		return fmt.Sprintf("value of %d bytes %.60q, want %d bytes %.60q", len(*l.Value), *l.Value, len(want.value), want.value)
	case l.Bytes != want.bytes || l.Truncated != want.truncated:
		return fmt.Sprintf("bytes %d truncated %t, want %d %t", l.Bytes, l.Truncated, want.bytes, want.truncated)
	case l.ExpiredAt != nil || l.Location != "span":
		return fmt.Sprintf("location %q expired_at %v, want span and null", l.Location, l.ExpiredAt)
	}
	return ""
}

func (f *splitSuite) ndjsonSplit(t *testing.T) {
	body, lines := f.download(t)
	assertValues(t, lines, f.new)
	// The format of today: the text lines have these fields and no other (nothing of the way a value is stored).
	fields := slices.Sorted(slices.Values(append([]string{"type"}, textColumns...)))
	for line := range strings.SplitSeq(body, "\n") {
		if !strings.Contains(line, `"text"`) {
			continue
		}
		var got map[string]json.RawMessage
		harness.DecodeJSON(t, line, &got)
		if string(got["type"]) == `"text"` && !slices.Equal(slices.Sorted(maps.Keys(got)), fields) {
			t.Fatalf("AC 1: fields of a text line %v, want %v", slices.Sorted(maps.Keys(got)), fields)
		}
	}
	// No value besides the ones sent, and the end line counts values, not messages.
	texts := harness.Select(lines, func(l harness.ExportLine) bool { return l.Type == "text" })
	harness.Equal(t, "AC 1 text lines", len(texts), len(f.new)+len(f.old))
	harness.Equal(t, "AC 1 end count of text", lines[len(lines)-1].Counts.Text, len(f.new)+len(f.old))
}

func (f *splitSuite) ndjsonOld(t *testing.T) {
	_, lines := f.download(t)
	assertValues(t, lines, f.old)
}

func (f *splitSuite) csvText(t *testing.T) {
	res := f.get(t, f.cred, f.a1.ProjectID, "?format=csv&type=text").RequireStatus(t, http.StatusOK)
	header, rows := parseCSV(t, res.Body)
	harness.Equal(t, "AC 1 text header", header, textColumns)
	col := func(r []string, name string) string { return r[column(t, textColumns, name)] }
	got := map[textID][]string{}
	for _, r := range rows {
		id := textID{col(r, "environment_id"), col(r, "span_id"), col(r, "key")}
		got[id] = append(got[id], col(r, "value"))
	}
	harness.Equal(t, "AC 1 CSV text rows", len(rows), len(f.new)+len(f.old))
	failed := 0
	for _, want := range []map[textID]textValue{f.old, f.new} {
		for id, w := range want {
			if values := got[id]; len(values) != 1 || values[0] != w.value {
				failed++
			}
		}
	}
	harness.Equal(t, "AC 1 CSV values not whole and once", failed, 0)
}
