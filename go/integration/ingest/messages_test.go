//go:build integration

package ingest

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// The cases of this file check that each message and long text is stored once per environment (span_text_content), that
// no byte limit cuts it, and that every read rebuilds what was sent, whatever the order of arrival.

const (
	chatSystem = "You answer questions about the product."
	// chatDisplayLimit is the number of characters the chat shows of a message.
	chatDisplayLimit = 16_000
)

type messagesSuite struct{ s *harness.Server }

func TestMessageTexts(t *testing.T) {
	t.Parallel()
	m := &messagesSuite{s: harness.StartServer(t, harness.PrivateModels())}
	t.Run("a 20-turn chat stores each distinct message once per environment", m.longChatStoresEachMessageOnce)
	t.Run("a 10-turn chat writes one row per value, and an answer and its copy are one content", m.chatWritesOneRowPerValue)
	t.Run("arrival out of order stores and reads the same as in order", m.arrivalOrderChangesNothing)
	t.Run("a 200 KB message list is stored and shown whole", m.bigMessageListIsWhole)
	t.Run("a 200 KB plain text is stored and shown whole", m.bigPlainTextIsWhole)
	t.Run("a list of 300 messages keeps all of them", m.threeHundredMessagesAreKept)
	t.Run("histories of twenty thousand texts are stored whole: every turn keeps its question and its answer", m.longHistoriesAreStoredWhole)
	t.Run("messages that differ only in form share one content", m.sameMessageInAnotherFormIsOneContent)
	t.Run("messages the canonical form cannot keep apart stay apart", m.differentMessagesNeverShareAContent)
}

// message is one GenAI message in canonical form: sorted keys and no blanks.
func message(t *testing.T, role, text string) string {
	t.Helper()
	return harness.JSON(t, map[string]any{"role": role, "parts": []any{map[string]any{"type": "text", "content": text}}})
}

func messages(elements ...string) string { return "[" + strings.Join(elements, ",") + "]" }

func chatQuestionOf(n int) string { return fmt.Sprintf("Question number %d about the product?", n) }

// chatAnswerOf is an answer of about 5 KB.
func chatAnswerOf(n int) string {
	return fmt.Sprintf("Answer number %d. ", n) + strings.Repeat("A detail line. ", 350) + "End."
}

// history are the messages the model call of the turn n receives: the system prompt, every earlier question and answer,
// and the question of the turn.
func history(t *testing.T, n int) []string {
	t.Helper()
	out := []string{message(t, "system", chatSystem)}
	for i := 1; i < n; i++ {
		out = append(out, message(t, "user", chatQuestionOf(i)), message(t, "assistant", chatAnswerOf(i)))
	}
	return append(out, message(t, "user", chatQuestionOf(n)))
}

// chatTurnSpans are the root span of the turn n and the model call under it. rootText is added to the root.
func chatTurnSpans(t *testing.T, start time.Time, n int, rootText ...harness.KeyValue) (root, llm harness.OTLPSpan) {
	t.Helper()
	at := start.Add(time.Duration(n) * time.Second).Format(time.RFC3339)
	common := []harness.KeyValue{str("session.id", "long-chat"), str("user.id", "reader")}
	root = harness.WireSpan(harness.WireSpanOptions{
		TraceID: harness.TraceOf(n), SpanID: harness.SpanOf(n), Name: "agent", Start: harness.Nano(at, 0), End: harness.Nano(at, 500),
		Attributes: append(append([]harness.KeyValue{str("openinference.span.kind", "AGENT")}, common...), rootText...),
	})
	llm = harness.WireSpan(harness.WireSpanOptions{
		TraceID: harness.TraceOf(n), SpanID: harness.SpanOf(100 + n), ParentSpanID: harness.SpanOf(n), Name: "chat",
		Start: harness.Nano(at, 100), End: harness.Nano(at, 400),
		Attributes: append([]harness.KeyValue{
			str("openinference.span.kind", "LLM"),
			str("gen_ai.input.messages", messages(history(t, n)...)),
			str("gen_ai.output.messages", messages(message(t, "assistant", chatAnswerOf(n)))),
		}, common...),
	})
	return root, llm
}

func exportOf(spans ...harness.OTLPSpan) map[string]any {
	return harness.ExportRequest(harness.ExportOptions{Spans: spans})
}

// contentRow is a row of span_text_content without its times.
type contentRow struct {
	Hash  string `db:"hash"`
	Value string `db:"value"`
	Bytes int    `db:"bytes"`
}

// contentOf is the row the data model asks for a value sent in canonical form: SHA-256 of its bytes.
func contentOf(value string) contentRow {
	sum := sha256.Sum256([]byte(value))
	return contentRow{Hash: hex.EncodeToString(sum[:]), Value: value, Bytes: len(value)}
}

func contents(t *testing.T, tenant harness.Tenant) []contentRow {
	t.Helper()
	return harness.Rows[contentRow](t, `select encode(hash, 'hex') as hash, value, bytes from span_text_content
		where environment_id = $1 order by 1`, tenant.EnvironmentID)
}

// expectedContents are the rows of the distinct values, ordered by hash.
func expectedContents(values ...string) []contentRow {
	rows := make([]contentRow, len(values))
	for i, value := range values {
		rows[i] = contentOf(value)
	}
	slices.SortFunc(rows, func(a, b contentRow) int { return strings.Compare(a.Hash, b.Hash) })
	return slices.Compact(rows)
}

// splitValue is the value of one attribute of a span rebuilt from its content hashes, as the data model defines it:
// a message list is its contents joined by commas between brackets, any other text is its one content. Parts is the
// number of hashes of the row.
type splitValue struct {
	SpanID    string `db:"span_id"`
	Key       string `db:"key"`
	Parts     int    `db:"parts"`
	Bytes     int    `db:"bytes"`
	Truncated bool   `db:"truncated"`
	Inline    bool   `db:"inline"`
	Value     string `db:"value"`
}

func splitValues(t *testing.T, tenant harness.Tenant) []splitValue {
	t.Helper()
	return harness.Rows[splitValue](t, `select s.span_id, s.key, cardinality(s.content_hashes) as parts, s.bytes,
		s.truncated, s.value is not null as inline,
		case when s.key in ('gen_ai.input.messages', 'gen_ai.output.messages') then '[' || j.joined || ']'
			else j.joined end as value
		from span_text s cross join lateral (select coalesce(string_agg(c.value, ',' order by u.n), '') as joined
			from unnest(s.content_hashes) with ordinality u(hash, n)
			join span_text_content c on c.tenant_id = s.tenant_id and c.project_id = s.project_id
				and c.environment_id = s.environment_id and c.hash = u.hash) j
		where s.environment_id = $1 and s.content_hashes is not null order by s.span_id, s.key`, tenant.EnvironmentID)
}

// wholeValue is the split value of a span attribute that was sent as value and is stored as parts contents.
func wholeValue(spanID, key, value string, parts int) splitValue {
	return splitValue{SpanID: spanID, Key: key, Parts: parts, Bytes: len(value), Value: value}
}

// longChatStoresEachMessageOnce is AC 1: every turn re-sends the whole history and each distinct message is one content
// row of the environment.
func (m *messagesSuite) longChatStoresEachMessageOnce(t *testing.T) {
	const turns = 20
	tenant := harness.SeedTenant(t, "long-chat")
	other := harness.SeedEnvironment(t, tenant, "long-chat-other")
	start := time.Now().UTC().Add(-time.Hour)
	var want []splitValue
	var distinct []string
	for n := 1; n <= turns; n++ {
		root, llm := chatTurnSpans(t, start, n)
		harness.IngestOK(t, m.s, tenant.Secret, exportOf(root, llm))
		output := messages(message(t, "assistant", chatAnswerOf(n)))
		want = append(want,
			wholeValue(harness.SpanOf(100+n), "gen_ai.input.messages", messages(history(t, n)...), 2*n),
			wholeValue(harness.SpanOf(100+n), "gen_ai.output.messages", output, 1))
		distinct = append(distinct, message(t, "user", chatQuestionOf(n)), message(t, "assistant", chatAnswerOf(n)))
	}
	distinct = append(distinct, message(t, "system", chatSystem))

	stored := contents(t, tenant)
	harness.Equal(t, "AC 1 distinct messages of the chat", len(stored), 2*turns+1)
	harness.Equal(t, "AC 1 content rows", stored, expectedContents(distinct...))
	slices.SortFunc(want, func(a, b splitValue) int { return strings.Compare(a.SpanID+a.Key, b.SpanID+b.Key) })
	harness.Equal(t, "AC 1 one row per value, and its contents give the value received", splitValues(t, tenant), want)

	// per environment: another environment of the project gets its own rows, and this one does not change
	root, llm := chatTurnSpans(t, start, 2)
	harness.IngestOK(t, m.s, other.Secret, exportOf(root, llm))
	harness.Equal(t, "AC 1 content rows of the other environment", contents(t, other),
		expectedContents(append(history(t, 2), message(t, "assistant", chatAnswerOf(2)))...))
	harness.Equal(t, "AC 1 content rows after the other environment", contents(t, tenant), stored)
}

// chatWritesOneRowPerValue is AC 1 of the one-row-per-value model: each model call of a 10-turn chat writes one row for
// its input list and one for its output list, whatever the length of the history. The answer arrives with a
// finish_reason and the next input re-sends it without: one content, with the bytes of the first to arrive.
func (m *messagesSuite) chatWritesOneRowPerValue(t *testing.T) {
	const turns = 10
	tenant := harness.SeedTenant(t, "row-per-value")
	start := time.Now().UTC().Add(-time.Hour)
	system := message(t, "system", chatSystem)
	sent := []string{system}   // the history as the next call sends it
	stored := []string{system} // the history as its contents hold it
	distinct := []contentRow{contentOf(system)}
	var want []splitValue
	for n := 1; n <= turns; n++ {
		question, answer := message(t, "user", chatQuestionOf(n)), message(t, "assistant", chatAnswerOf(n))
		finished := harness.JSON(t, map[string]any{
			"role": "assistant", "finish_reason": "stop",
			"parts": []any{map[string]any{"type": "text", "content": chatAnswerOf(n)}},
		})
		sent, stored = append(sent, question), append(stored, question)
		input, output := messages(sent...), messages(finished)
		at := start.Add(time.Duration(n) * time.Second).Format(time.RFC3339)
		harness.IngestOK(t, m.s, tenant.Secret, exportOf(harness.WireSpan(harness.WireSpanOptions{
			TraceID: harness.TraceOf(n), SpanID: harness.SpanOf(n), Name: "chat", Start: harness.Nano(at, 0), End: harness.Nano(at, 500),
			Attributes: []harness.KeyValue{
				str("openinference.span.kind", "LLM"), str("session.id", "row-per-value"),
				str("gen_ai.input.messages", input), str("gen_ai.output.messages", output),
			},
		})))
		// the received size is that of the input sent; its contents give the answers as first received
		want = append(want,
			splitValue{SpanID: harness.SpanOf(n), Key: "gen_ai.input.messages", Parts: 2 * n, Bytes: len(input), Value: messages(stored...)},
			wholeValue(harness.SpanOf(n), "gen_ai.output.messages", output, 1))
		// the hash is that of the message without finish_reason, the stored bytes are those of the answer
		reply := contentRow{Hash: contentOf(answer).Hash, Value: finished, Bytes: len(finished)}
		distinct = append(distinct, contentOf(question), reply)
		sent, stored = append(sent, answer), append(stored, finished)
	}

	harness.Equal(t, "AC 1 span_text rows of the chat", harness.One[int](t,
		`select count(*)::int from span_text where environment_id = $1`, tenant.EnvironmentID), 2*turns)
	slices.SortFunc(distinct, func(a, b contentRow) int { return strings.Compare(a.Hash, b.Hash) })
	harness.Equal(t, "AC 1 each distinct message once, an answer and its copy as one", contents(t, tenant), distinct)
	harness.Equal(t, "AC 1 the hashes of each row, in order", splitValues(t, tenant), want)
}

// storedText is a row of span_text without the ids of the environment and the times.
type storedText struct {
	SpanID    string   `db:"span_id"`
	Key       string   `db:"key"`
	Hashes    []string `db:"hashes"`
	Value     *string  `db:"value"`
	Bytes     int      `db:"bytes"`
	Truncated bool     `db:"truncated"`
}

func storedTextRows(t *testing.T, tenant harness.Tenant) []storedText {
	t.Helper()
	return harness.Rows[storedText](t, `select span_id, key, case when content_hashes is not null then
			array(select encode(u.hash, 'hex') from unnest(content_hashes) with ordinality u(hash, n) order by u.n) end as hashes,
		value, bytes, truncated from span_text where environment_id = $1 order by span_id, location, key`, tenant.EnvironmentID)
}

// shownText is a text of a read, without the times.
type shownText struct {
	State string
	Text  *string
}

// textOrState is the text shown, or the state in angle brackets when there is none.
func (s shownText) textOrState() string {
	if s.Text == nil {
		return "<" + s.State + ">"
	}
	return *s.Text
}

// shownTurn is what every read shows of one turn: Detail, the chat, the questions list and the judge input. The questions
// list of a turn is that of its conversation (the contract of chat/scores), so it holds every question.
type shownTurn struct {
	DetailPrompt, DetailAnswer, ChatQuestion, ChatAnswer shownText
	Listed                                               []string
	JudgeQuestion, JudgeAnswer                           string
}

var (
	judgeQuestionMark = regexp.MustCompile(`(?s)<question-\w+>\n(.*?)\n</question-\w+>`)
	judgeAnswerMark   = regexp.MustCompile(`(?s)<answer-\w+>\n(.*?)\n</answer-\w+>`)
)

// marked is the text of the judge prompt between the marks.
func marked(t *testing.T, mark *regexp.Regexp, prompt string) string {
	t.Helper()
	found := mark.FindStringSubmatch(prompt)
	if found == nil {
		t.Fatalf("the judge prompt has no %s: %.300s", mark, prompt)
	}
	return found[1]
}

// shown reads the turns of the chat of the tenant through every read.
func (m *messagesSuite) shown(t *testing.T, tenant harness.Tenant, cred harness.Credential, turns int) []shownTurn {
	t.Helper()
	ref := harness.ConversationRefOf(t, m.s, cred, tenant, "long-chat", turns)
	judge := harness.NewJudge(t, m.s, cred, tenant, harness.NewFakeModel(t, nil))
	chat := harness.OK[struct {
		Turns []struct{ Question, Answer shownText }
	}](t, harness.Get(t, m.s, cred, tenant.API()+"/chat?limit=50&conversationRef="+ref))
	harness.Equal(t, "turns of the chat", len(chat.Turns), turns)
	out := make([]shownTurn, turns)
	for i := range out {
		turn := harness.Only(t, harness.TraceTurns[harness.TurnDetail](t, m.s, cred, tenant, harness.TraceOf(i+1)), "turn")
		detail := harness.OK[struct{ Prompt, Answer shownText }](t,
			harness.Get(t, m.s, cred, tenant.API()+"/turns/"+turn.Ref+"/text"))
		listed := harness.OK[struct{ Items []struct{ Question string } }](t,
			harness.Get(t, m.s, cred, tenant.API()+"/chat/scores?turnRef="+turn.Ref))
		preview := harness.OK[struct {
			Prompt, SkipReason *string
		}](t, harness.API(t, m.s, cred, http.MethodPost,
			harness.ProjectsPath+"/"+tenant.ProjectID+"/environments/"+tenant.EnvironmentID+"/evaluator-runs/preview",
			map[string]any{"evaluatorId": judge.EvaluatorID, "turnRef": turn.Ref}))
		harness.Equal(t, "skip reason of the judge", preview.SkipReason, nil)
		prompt := harness.Deref(t, preview.Prompt, "judge prompt")
		out[i] = shownTurn{
			DetailPrompt: detail.Prompt, DetailAnswer: detail.Answer,
			ChatQuestion: chat.Turns[i].Question, ChatAnswer: chat.Turns[i].Answer,
			Listed:        harness.Pluck(listed.Items, func(i struct{ Question string }) string { return i.Question }),
			JudgeQuestion: marked(t, judgeQuestionMark, prompt), JudgeAnswer: marked(t, judgeAnswerMark, prompt),
		}
	}
	return out
}

// arrivalOrderChangesNothing is AC 3: the model call of a turn before its root, in separate requests, and the turn N of a
// chat before the turn N-1, each with the shared history, give the rows and the reads of arrival in order.
func (m *messagesSuite) arrivalOrderChangesNothing(t *testing.T) {
	const turns = 4
	ordered, orderedCookie := harness.SeedOwnedTenant(t, "arrival-ordered")
	shuffled, shuffledCookie := harness.SeedOwnedTenant(t, "arrival-shuffled")
	start := time.Now().UTC().Add(-time.Hour)
	var inOrder, reversed []map[string]any
	var distinct []string
	for n := 1; n <= turns; n++ {
		root, llm := chatTurnSpans(t, start, n, str("output.value", chatAnswerOf(n)))
		inOrder = append(inOrder, exportOf(root), exportOf(llm))
		reversed = append([]map[string]any{exportOf(llm), exportOf(root)}, reversed...)
		distinct = append(distinct, message(t, "user", chatQuestionOf(n)), message(t, "assistant", chatAnswerOf(n)), chatAnswerOf(n))
	}
	harness.IngestAll(t, m.s, ordered.Secret, inOrder...)
	harness.IngestAll(t, m.s, shuffled.Secret, reversed...)
	distinct = append(distinct, message(t, "system", chatSystem))

	harness.Equal(t, "AC 3 content rows in order", contents(t, ordered), expectedContents(distinct...))
	harness.Equal(t, "AC 3 content rows out of order", contents(t, shuffled), contents(t, ordered))
	harness.Equal(t, "AC 3 span_text rows out of order", storedTextRows(t, shuffled), storedTextRows(t, ordered))

	want := m.shown(t, ordered, harness.Credential{Cookie: orderedCookie}, turns)
	got := m.shown(t, shuffled, harness.Credential{Cookie: shuffledCookie}, turns)
	for i := range turns {
		assertShows(t, want[i], chatQuestionOf(i+1), chatAnswerOf(i+1))
		harness.Equal(t, "questions list", want[i].Listed, []string{chatQuestionOf(1), chatQuestionOf(2), chatQuestionOf(3), chatQuestionOf(4)})
		harness.Equal(t, fmt.Sprintf("AC 3 reads of the turn %d out of order", i+1), got[i], want[i])
	}
}

// assertShows checks that every read of a turn shows the question and the answer.
func assertShows(t *testing.T, turn shownTurn, question, answer string) {
	t.Helper()
	stored := func(text string) shownText { return shownText{State: "stored", Text: &text} }
	harness.Equal(t, "question and answer of Detail", [2]shownText{turn.DetailPrompt, turn.DetailAnswer}, [2]shownText{stored(question), stored(answer)})
	harness.Equal(t, "question and answer of the chat", [2]shownText{turn.ChatQuestion, turn.ChatAnswer}, [2]shownText{stored(question), stored(answer)})
	harness.Equal(t, "question and answer of the judge", [2]string{turn.JudgeQuestion, turn.JudgeAnswer}, [2]string{question, answer})
}

// bigText is a text of about 200 KB in which every line is different, so a lost or repeated piece shows.
func bigText(label string) string {
	var b strings.Builder
	for i := 0; b.Len() < 200<<10; i++ {
		fmt.Fprintf(&b, "%s line %07d. ", label, i)
	}
	b.WriteString("Last words of " + label + ".")
	return b.String()
}

// oneTurn ingests one agent span with the attributes and returns the reads of its turn.
func (m *messagesSuite) oneTurn(t *testing.T, attrs ...harness.KeyValue) (tenant harness.Tenant, cred harness.Credential, textURL string) {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, "one-turn")
	cred = harness.Credential{Cookie: cookie}
	at := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	harness.IngestOK(t, m.s, tenant.Secret, exportOf(harness.WireSpan(harness.WireSpanOptions{
		SpanID: harness.SpanOf(1), TraceID: harness.TraceOf(1), Name: "agent", Start: harness.Nano(at, 0), End: harness.Nano(at, 500),
		Attributes: append([]harness.KeyValue{str("openinference.span.kind", "AGENT")}, attrs...),
	})))
	turn := harness.Only(t, harness.TraceTurns[harness.TurnDetail](t, m.s, cred, tenant, harness.TraceOf(1)), "turn")
	return tenant, cred, tenant.API() + "/turns/" + turn.Ref + "/text"
}

type turnTexts struct{ Prompt, Answer shownText }

// assertWholeInReads checks a 200 KB question and answer: whole in Detail, the stored values whole with original=true,
// and cut to the display limit in the chat.
func (m *messagesSuite) assertWholeInReads(t *testing.T, cred harness.Credential, tenant harness.Tenant, textURL string, question, answer, storedInput, storedOutput string) {
	t.Helper()
	detail := harness.OK[turnTexts](t, harness.Get(t, m.s, cred, textURL))
	assertWholeText(t, "question of Detail", detail.Prompt, question)
	assertWholeText(t, "answer of Detail", detail.Answer, answer)
	original := harness.OK[turnTexts](t, harness.Get(t, m.s, cred, textURL+"?original=true"))
	assertWholeText(t, "question of Show original", original.Prompt, storedInput)
	assertWholeText(t, "answer of Show original", original.Answer, storedOutput)

	type cutText struct {
		Text *string
		Cut  bool
	}
	page := harness.OK[struct {
		Turns []struct{ Question, Answer cutText }
	}](t, harness.Get(t, m.s, cred, tenant.API()+"/chat?traceId="+harness.TraceOf(1)))
	turn := harness.Only(t, page.Turns, "chat turn")
	for what, c := range map[string]struct {
		got  cutText
		sent string
	}{"question": {turn.Question, question}, "answer": {turn.Answer, answer}} {
		text := strings.TrimSuffix(harness.Deref(t, c.got.Text, what+" of the chat"), "\u2026")
		length := utf8.RuneCountInString(text)
		if !c.got.Cut || length > chatDisplayLimit || length < chatDisplayLimit-100 || !strings.HasPrefix(c.sent, text) {
			t.Errorf("AC 2 %s of the chat: cut %t, %d characters, want the first %d of the message", what, c.got.Cut, length, chatDisplayLimit)
		}
	}
}

// assertWholeText checks a stored text without printing it.
func assertWholeText(t *testing.T, what string, got shownText, want string) {
	t.Helper()
	text := harness.Deref(t, got.Text, what)
	if got.State != "stored" || text != want {
		t.Errorf("AC 2 %s: state %q, %d bytes, want stored and the %d bytes sent", what, got.State, len(text), len(want))
	}
}

// bigMessageListIsWhole is AC 2 for a message of a list.
func (m *messagesSuite) bigMessageListIsWhole(t *testing.T) {
	question, answer := bigText("question"), bigText("answer")
	input := messages(message(t, "system", chatSystem), message(t, "user", question))
	output := messages(message(t, "assistant", answer))
	tenant, cred, textURL := m.oneTurn(t, str("gen_ai.input.messages", input), str("gen_ai.output.messages", output))

	harness.Equal(t, "AC 2 content rows", len(contents(t, tenant)), 3)
	if !slices.Equal(contents(t, tenant), expectedContents(message(t, "system", chatSystem), message(t, "user", question), message(t, "assistant", answer))) {
		t.Error("AC 2 the content rows are not the three messages, whole")
	}
	want := []splitValue{wholeValue(harness.SpanOf(1), "gen_ai.input.messages", input, 2), wholeValue(harness.SpanOf(1), "gen_ai.output.messages", output, 1)}
	if !slices.Equal(splitValues(t, tenant), want) {
		t.Error("AC 2 the contents do not give the values received, or a row is cut")
	}
	m.assertWholeInReads(t, cred, tenant, textURL, question, answer, input, output)
}

// bigPlainTextIsWhole is AC 2 for a message that is a plain text value.
func (m *messagesSuite) bigPlainTextIsWhole(t *testing.T) {
	question, answer := bigText("question"), bigText("answer")
	tenant, cred, textURL := m.oneTurn(t, str("input.value", question), str("output.value", answer))

	if !slices.Equal(contents(t, tenant), expectedContents(question, answer)) {
		t.Error("AC 2 the content rows are not the two texts, whole")
	}
	want := []splitValue{wholeValue(harness.SpanOf(1), "input.value", question, 1), wholeValue(harness.SpanOf(1), "output.value", answer, 1)}
	if !slices.Equal(splitValues(t, tenant), want) {
		t.Error("AC 2 the contents do not give the values received, or a row is cut")
	}
	m.assertWholeInReads(t, cred, tenant, textURL, question, answer, question, answer)
}

// threeHundredMessagesAreKept is AC 5: the row limit of a span counts values, not messages.
func (m *messagesSuite) threeHundredMessagesAreKept(t *testing.T) {
	const size = 300
	list := make([]string, size)
	for i := range list {
		role := "user"
		if i%2 == 0 && i != size-1 {
			role = "assistant"
		}
		list[i] = message(t, role, fmt.Sprintf("Message %d of the list", i))
	}
	input := messages(list...)
	tenant, cred, textURL := m.oneTurn(t, str("gen_ai.input.messages", input), str("output.value", "An answer."))

	harness.Equal(t, "AC 5 content rows", len(contents(t, tenant)), size)
	harness.Equal(t, "AC 5 the row of the list", splitValues(t, tenant), []splitValue{wholeValue(harness.SpanOf(1), "gen_ai.input.messages", input, size)})
	harness.Equal(t, "AC 5 marker of omitted values", harness.One[int](t,
		`select count(*)::int from span_text where environment_id = $1 and key = 'ctxflow.text.omitted'`, tenant.EnvironmentID), 0)
	original := harness.OK[turnTexts](t, harness.Get(t, m.s, cred, textURL+"?original=true"))
	harness.Equal(t, "AC 5 the list in Show original", harness.Deref(t, original.Prompt.Text, "question"), input)
	detail := harness.OK[turnTexts](t, harness.Get(t, m.s, cred, textURL))
	harness.Equal(t, "AC 5 the last message is the question", harness.Deref(t, detail.Prompt.Text, "question"), "Message 299 of the list")
}

// sendLists ingests one turn per message list into one environment, in order, and returns the Show original URL of each.
func (m *messagesSuite) sendLists(t *testing.T, lists ...string) (harness.Tenant, harness.Credential, []string) {
	t.Helper()
	tenant, cookie := harness.SeedOwnedTenant(t, "canonical")
	cred := harness.Credential{Cookie: cookie}
	urls := make([]string, len(lists))
	for i, list := range lists {
		at := time.Now().UTC().Add(-time.Hour).Add(time.Duration(i) * time.Second).Format(time.RFC3339)
		harness.IngestOK(t, m.s, tenant.Secret, exportOf(harness.WireSpan(harness.WireSpanOptions{
			TraceID: harness.TraceOf(i + 1), SpanID: harness.SpanOf(i + 1), Name: "agent", Start: harness.Nano(at, 0), End: harness.Nano(at, 500),
			Attributes: []harness.KeyValue{str("openinference.span.kind", "AGENT"), str("gen_ai.input.messages", list)},
		})))
	}
	for i := range lists {
		turn := harness.Only(t, harness.TraceTurns[harness.TurnDetail](t, m.s, cred, tenant, harness.TraceOf(i+1)), "turn")
		urls[i] = tenant.API() + "/turns/" + turn.Ref + "/text?original=true"
	}
	return tenant, cred, urls
}

// assertLists checks that each turn gives the value wanted, in Show original and in the contents of its row.
func (m *messagesSuite) assertLists(t *testing.T, tenant harness.Tenant, cred harness.Credential, urls, want []string) {
	t.Helper()
	parts := splitValues(t, tenant)
	harness.Equal(t, "split values", len(parts), len(want))
	for i, url := range urls {
		original := harness.OK[turnTexts](t, harness.Get(t, m.s, cred, url))
		harness.Equal(t, fmt.Sprintf("Show original of the turn %d", i+1), harness.Deref(t, original.Prompt.Text, "question"), want[i])
		harness.Equal(t, fmt.Sprintf("rebuilt value of the turn %d", i+1), parts[i].Value, want[i])
	}
}

// sameMessageInAnotherFormIsOneContent is the canonical hash: key order and blanks do not make another content, and the
// stored bytes are those of the first to arrive.
func (m *messagesSuite) sameMessageInAnotherFormIsOneContent(t *testing.T) {
	const canonical = `{"parts":[{"content":"Same words","type":"text"}],"role":"user"}`
	const otherForm = `{ "role": "user", "parts": [ { "type": "text", "content": "Same words" } ] }`
	tenant, cred, urls := m.sendLists(t, messages(canonical), messages(otherForm))

	harness.Equal(t, "content rows", contents(t, tenant), expectedContents(canonical))
	m.assertLists(t, tenant, cred, urls, []string{messages(canonical), messages(canonical)})
}

// differentMessagesNeverShareAContent is the canonical hash for JSON that re-encoding would merge: a lone surrogate
// escape and a duplicate key are hashed as their exact bytes.
func (m *messagesSuite) differentMessagesNeverShareAContent(t *testing.T) {
	const user = `"role":"user"}`
	for _, tc := range []struct{ name, first, second string }{
		{"two lone surrogates", `{"content":"a \ud800 b",` + user, `{"content":"a \udc00 b",` + user},
		{"a lone surrogate and the replacement character", `{"content":"a \ud800 b",` + user, "{\"content\":\"a \ufffd b\"," + user},
		{"a duplicate key", `{"content":"Same words",` + user, `{"content":"Hidden words","content":"Same words",` + user},
		{"two duplicate keys", `{"content":"One","content":"Same words",` + user, `{"content":"Two","content":"Same words",` + user},
		{
			"a duplicate key in depth",
			`{"parts":[{"content":"Same words","type":"text"}],` + user,
			`{"parts":[{"content":"Hidden words","content":"Same words","type":"text"}],` + user,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tenant, cred, urls := m.sendLists(t, messages(tc.first), messages(tc.second))

			harness.Equal(t, "content rows", contents(t, tenant), expectedContents(tc.first, tc.second))
			m.assertLists(t, tenant, cred, urls, []string{messages(tc.first), messages(tc.second)})
		})
	}
}

// flatHistory are the flat OpenInference rows of a model call: 101 messages that alternate person and model, the last
// one the question of the turn, and one output message. Each message is two texts: role and content.
func flatHistory(turn int, question, answer string) []harness.KeyValue {
	const size = 101
	var attrs []harness.KeyValue
	message := func(key, role, content string) {
		attrs = append(attrs, str(key+".message.role", role), str(key+".message.content", content))
	}
	for i := range size {
		role, content := "user", fmt.Sprintf("Old message %d of turn %d", i, turn)
		if i%2 == 1 {
			role = "assistant"
		}
		if i == size-1 {
			content = question
		}
		message(fmt.Sprintf("llm.input_messages.%d", i), role, content)
	}
	message("llm.output_messages.0", "assistant", answer)
	return attrs
}

// historyTurn is a turn of the request: its model calls and then its agent span, as an SDK exports them. An agent span
// without own text leaves the question and the answer to the model calls.
type historyTurn struct {
	calls   int
	ownText bool
}

// longHistoriesAreStoredWhole is the rule of bytes only: there is no limit on the texts of a span or of a request, so
// flat histories of about twenty thousand texts in one request under the body limit are all stored.
func (m *messagesSuite) longHistoriesAreStoredWhole(t *testing.T) {
	var turns []historyTurn
	for range 8 {
		turns = append(turns, historyTurn{calls: 2, ownText: true})
	}
	// one agent turn of many model calls
	long := len(turns)
	turns = append(turns, historyTurn{calls: 60, ownText: true})
	for i := range 12 {
		turns = append(turns, historyTurn{calls: 2, ownText: i%2 == 0})
	}
	question := func(k int) string { return fmt.Sprintf("The question of turn %d?", k) }
	answer := func(k int) string { return fmt.Sprintf("The answer of turn %d.", k) }

	var spans []harness.OTLPSpan
	id := 0
	for k, turn := range turns {
		at := time.Now().UTC().Add(-time.Hour).Add(time.Duration(k) * time.Second).Format(time.RFC3339)
		id++
		root := harness.SpanOf(id)
		for c := range turn.calls {
			reply := answer(k)
			if c < turn.calls-1 {
				reply = fmt.Sprintf("Step %d of turn %d", c, k)
			}
			id++
			spans = append(spans, harness.WireSpan(harness.WireSpanOptions{
				TraceID: harness.TraceOf(k + 1), SpanID: harness.SpanOf(id), ParentSpanID: root, Name: "chat",
				Start: harness.Nano(at, 10+c), End: harness.Nano(at, 11+c),
				Attributes: append(flatHistory(k, question(k), reply), str("openinference.span.kind", "LLM")),
			}))
		}
		attrs := []harness.KeyValue{str("openinference.span.kind", "AGENT")}
		if turn.ownText {
			attrs = append(attrs, str("input.value", question(k)), str("output.value", answer(k)))
		}
		spans = append(spans, harness.WireSpan(harness.WireSpanOptions{
			TraceID: harness.TraceOf(k + 1), SpanID: root, Name: "agent",
			Start: harness.Nano(at, 0), End: harness.Nano(at, 500), Attributes: attrs,
		}))
	}

	tenant, cookie := harness.SeedOwnedTenant(t, "request-order")
	cred := harness.Credential{Cookie: cookie}
	harness.AssertPartialSuccess(t, harness.PostTraces(t, m.s, tenant.Secret, exportOf(spans...)), harness.WireJSON)
	calls := 0
	for _, turn := range turns {
		calls += turn.calls
	}
	// SQL on purpose: no read of the API lists the texts of a span. A model call has 101 input messages and one output.
	harness.Equal(t, "text rows of the indexed messages, and omitted markers", harness.One[[]int](t, `select array[
		count(*) filter (where key like 'llm.%'), count(*) filter (where key = 'ctxflow.text.omitted')]::int[]
		from span_text where environment_id = $1`, tenant.EnvironmentID), []int{calls * 102 * 2, 0})

	for k, turn := range turns {
		name := fmt.Sprintf("turn %d, %d model calls, own text %t", k, turn.calls, turn.ownText)
		ref := harness.Only(t, harness.TraceTurns[harness.TurnDetail](t, m.s, cred, tenant, harness.TraceOf(k+1)), name).Ref
		detail := harness.OK[struct{ Prompt, Answer shownText }](t, harness.Get(t, m.s, cred, tenant.API()+"/turns/"+ref+"/text"))
		chat := harness.OK[struct {
			Turns []struct{ Question, Answer shownText }
		}](t, harness.Get(t, m.s, cred, tenant.API()+"/chat?traceId="+harness.TraceOf(k+1)))
		shown := harness.Only(t, chat.Turns, "chat turn of "+name)
		want := [2]string{question(k), answer(k)}
		assertTurn := func(where string, q, a shownText) {
			t.Helper()
			harness.Equal(t, "question and answer of "+name+" in "+where,
				[2]string{q.textOrState(), a.textOrState()}, want)
		}
		assertTurn("Detail", detail.Prompt, detail.Answer)
		assertTurn("the chat", shown.Question, shown.Answer)
		original := harness.OK[struct{ Prompt shownText }](t,
			harness.Get(t, m.s, cred, tenant.API()+"/turns/"+ref+"/text?original=true"))
		harness.Equal(t, "state of the input in Show original of "+name, original.Prompt.State, "stored")
		if k == long {
			got := m.mcpTexts(t, cred, tenant, ref)
			assertTurn("MCP getTurnText", got.Prompt, got.Answer)
		}
	}
	m.longToolLoopIsStoredWhole(t, tenant, cred, len(turns))
}

// mcpTexts is the question and the answer of a turn as the MCP tool getTurnText gives them to a viewer service key.
func (m *messagesSuite) mcpTexts(t *testing.T, cred harness.Credential, tenant harness.Tenant, ref string) (got struct{ Prompt, Answer shownText }) {
	t.Helper()
	key := harness.OK[harness.MintedSecret](t, harness.API(t, m.s, cred, http.MethodPost, "/api/v1/organization/service-keys",
		map[string]any{"name": "mcp-" + harness.RandomToken(8), "role": harness.RoleViewer}))
	return harness.ToolJSON[struct{ Prompt, Answer shownText }](t, harness.CallTool(t, m.s, key.Secret, "getTurnText",
		map[string]string{"environmentId": tenant.EnvironmentID, "turnRef": ref}))
}

// longToolLoopIsStoredWhole is a span of hundreds of texts: a history of the question and then tool calls and their
// results. Every message is stored, so the question is shown and the input as Show original gives it is complete.
func (m *messagesSuite) longToolLoopIsStoredWhole(t *testing.T, tenant harness.Tenant, cred harness.Credential, turn int) {
	t.Helper()
	const size, question, answer = 300, "Which orders are late?", "Two orders are late."
	attrs := []harness.KeyValue{
		str("openinference.span.kind", "LLM"),
		str("llm.input_messages.0.message.role", "user"), str("llm.input_messages.0.message.content", question),
		str("llm.output_messages.0.message.role", "assistant"), str("llm.output_messages.0.message.content", answer),
	}
	for i := 1; i < size; i++ {
		key := fmt.Sprintf("llm.input_messages.%d.message", i)
		if i%2 == 1 {
			attrs = append(attrs, str(key+".role", "assistant"),
				str(key+".tool_calls.0.tool_call.id", fmt.Sprintf("call-%d", i)),
				str(key+".tool_calls.0.tool_call.function.name", "find_orders"),
				str(key+".tool_calls.0.tool_call.function.arguments", fmt.Sprintf(`{"page":%d}`, i)))
			continue
		}
		attrs = append(attrs, str(key+".role", "tool"), str(key+".tool_call_id", fmt.Sprintf("call-%d", i-1)),
			str(key+".content", fmt.Sprintf("Page %d of the orders", i)))
	}
	at := time.Now().UTC().Add(-30 * time.Minute).Format(time.RFC3339)
	trace, root := harness.TraceOf(turn+1), harness.SpanOf(1000)
	response := harness.PostTraces(t, m.s, tenant.Secret, exportOf(
		harness.WireSpan(harness.WireSpanOptions{
			TraceID: trace, SpanID: harness.SpanOf(1001), ParentSpanID: root, Name: "chat",
			Start: harness.Nano(at, 10), End: harness.Nano(at, 20), Attributes: attrs,
		}),
		harness.WireSpan(harness.WireSpanOptions{
			TraceID: trace, SpanID: root, Name: "agent",
			Start: harness.Nano(at, 0), End: harness.Nano(at, 500), Attributes: []harness.KeyValue{str("openinference.span.kind", "AGENT")},
		})))
	response.RequireStatus(t, http.StatusOK)
	// the limit of 128 attributes per list still leaves out attributes of the tool calls; it leaves out no text
	if strings.Contains(string(response.Body), "texts left out") {
		t.Errorf("no text of an accepted request is left out: %s", response.Body)
	}
	// SQL on purpose: no read of the API lists the texts of a span
	harness.Equal(t, "contents of the input messages, and omitted markers", harness.One[[]int](t, `select array[
		count(*) filter (where key like 'llm.input_messages.%.message.content'),
		count(*) filter (where key = 'ctxflow.text.omitted')]::int[]
		from span_text where environment_id = $1 and span_id = $2`, tenant.EnvironmentID, harness.SpanOf(1001)),
		// the question and the result of each of the 149 tool calls
		[]int{150, 0})

	ref := harness.Only(t, harness.TraceTurns[harness.TurnDetail](t, m.s, cred, tenant, trace), "turn of the tool loop").Ref
	detail := harness.OK[struct{ Prompt, Answer shownText }](t, harness.Get(t, m.s, cred, tenant.API()+"/turns/"+ref+"/text"))
	chat := harness.OK[struct {
		Turns []struct{ Question, Answer shownText }
	}](t, harness.Get(t, m.s, cred, tenant.API()+"/chat?traceId="+trace))
	shown := harness.Only(t, chat.Turns, "chat turn of the tool loop")
	mcp := m.mcpTexts(t, cred, tenant, ref)
	for where, got := range map[string][2]shownText{
		"Detail": {detail.Prompt, detail.Answer}, "the chat": {shown.Question, shown.Answer}, "MCP getTurnText": {mcp.Prompt, mcp.Answer},
	} {
		harness.Equal(t, "state of the question, question and answer of the tool loop in "+where,
			[3]string{got[0].State, got[0].textOrState(), got[1].textOrState()}, [3]string{"stored", question, answer})
	}
	original := harness.OK[struct{ Prompt shownText }](t, harness.Get(t, m.s, cred, tenant.API()+"/turns/"+ref+"/text?original=true"))
	harness.Equal(t, "state of the input in Show original", original.Prompt.State, "stored")
}
