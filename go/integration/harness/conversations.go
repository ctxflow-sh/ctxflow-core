package harness

import (
	"net/http"
	"strconv"
	"testing"
	"time"
)

// Question and Answer are the texts of the turn n that ConversationTurn sends.
func Question(n int) string { return "question " + strconv.Itoa(n) }

// Answer is the answer of the turn n.
func Answer(n int) string { return "answer " + strconv.Itoa(n) }

// ConversationTurn is one agent turn of the end user in the conversation session: trace n, started after the turns
// with a lower n of the same hour, with a question and an answer.
func ConversationTurn(n int, session, user string) map[string]any {
	at := time.Now().UTC().Add(-time.Hour).Add(time.Duration(n) * time.Second).Format(time.RFC3339)
	return ExportRequest(ExportOptions{Spans: []OTLPSpan{WireSpan(WireSpanOptions{
		TraceID: TraceOf(n), SpanID: SpanOf(n), Name: "agent", Start: Nano(at, 0), End: Nano(at, 500),
		Attributes: []KeyValue{
			Attribute("openinference.span.kind", "AGENT"), Attribute("session.id", session), Attribute("user.id", user),
			Attribute("input.value", Question(n)), Attribute("output.value", Answer(n)),
		},
	})}})
}

// ConversationRefOf is the public ref of the conversation session of the environment, once it has turns turns.
func ConversationRefOf(t testing.TB, s *Server, cred Credential, tenant Tenant, session string, turns int) string {
	t.Helper()
	type conversation struct{ Ref, Key string }
	ref := Eventually(t, 60*time.Second, func() (string, bool) {
		page := OK[Page[conversation]](t, Get(t, s, cred, tenant.API()+"/conversations?"+Window+"&limit=100"))
		for _, c := range page.Items {
			if c.Key == session {
				return c.Ref, true
			}
		}
		return "", false
	})
	// the span rows catch up on read, so the last turns may show after the conversation does
	Eventually(t, 60*time.Second, func() (int, bool) {
		n := Decode[struct {
			TurnCount int `json:"turnCount"`
		}](t, API(t, s, cred, http.MethodGet, tenant.API()+"/chat?conversationRef="+ref, nil)).TurnCount
		return n, n == turns
	})
	return ref
}
