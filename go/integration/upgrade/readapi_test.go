//go:build upgrade

package upgrade

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// conversationBody is the part of a conversation summary of the read API that the test reads.
type conversationBody struct {
	Ref string `json:"ref"`
}

// readAPIMatches checks the read API of the environment of fixture name against the reference of expected.json: the
// conversations, the turns, the tool calls and retrieved chunks in the tables, the metrics and the omissions.
func (u *upgrade) readAPIMatches(t *testing.T, name string) {
	want := u.expected.Counts[name]
	env := u.envs[name]
	base := envPath(env.id)
	srv, cred := u.current.server(), u.user()

	conversations := harness.Paged[conversationBody](t, srv, cred, base+"/conversations?"+harness.Window+"&limit=100")
	harness.Equal(t, "conversations", len(conversations), want.Conversations)
	turns := 0
	for _, c := range conversations {
		turns += len(harness.Paged[struct{}](t, srv, cred, fmt.Sprintf("%s/conversations/%s/turns?limit=100", base, c.Ref)))
	}
	harness.Equal(t, "turns", turns, want.Turns)

	// Tool calls and retrieved chunks as the span-read integration test counts them: from the rows of span.
	row := strings.TrimSpace(u.stack.psql(t, fmt.Sprintf(`select
		 (select count(distinct (trace_id, span_id)) from span where environment_id = '%[1]s' and tool_name is not null),
		 (select count(distinct (trace_id, span_id)) from span where environment_id = '%[1]s' and tool_name is not null and tool_side = 'client'),
		 (select count(distinct (trace_id, span_id)) from span where environment_id = '%[1]s' and tool_name is not null and tool_side = 'server'),
		 (select count(*) from span_document where environment_id = '%[1]s' and kind = 'chunk'),
		 (select count(*) from span_document where environment_id = '%[1]s' and kind = 'chunk' and declared is not null)`, env.id)))
	var calls, client, server, chunks, declared int
	if _, err := fmt.Sscanf(row, "%d|%d|%d|%d|%d", &calls, &client, &server, &chunks, &declared); err != nil {
		t.Fatalf("counts of the span tables: %q: %v", row, err)
	}
	harness.Equal(t, "tool calls, client, server, retrieved chunks", []int{calls, client, server, chunks},
		[]int{want.ToolCalls, want.ToolCallsClient, want.ToolCallsServer, want.RetrievedChunks})
	harness.Equal(t, "chunks with a declared id exist", declared > 0, want.RetrievedChunks > 0)

	harness.AssertFixtureUsage(t, srv, cred, base, name, u.expected.Usage[name])
}
