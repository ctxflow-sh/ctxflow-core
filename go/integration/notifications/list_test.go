//go:build integration

package notifications

import (
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

func TestNotificationList(t *testing.T) {
	f := newSuite(t)
	p := worldMember(f.w.A, harness.RoleOwner)
	f.fill(t, p, warnAt)
	n := f.only(t, p, "inbox")

	t.Run("filters an unread warning by box, severity and unread; a condition does not use up the limit", func(t *testing.T) {
		f.assertMatches(t, p, map[string]int{
			"": 1, "?box=inbox": 1, "?box=archived": 0,
			"?severity=info": 1, "?severity=warning": 0, "?severity=critical": 0,
			"?unread=true": 1, "?unread=false": 0,
			"?limit=1": 1, "?limit=100": 1,
			"?box=inbox&severity=info&unread=true&limit=1": 1,
		})
	})
	t.Run("once read, unread=false keeps it and unread=true drops it", func(t *testing.T) {
		f.patch(t, p, n.Ref, map[string]any{"read": true})
		f.assertMatches(t, p, map[string]int{"": 1, "?unread=true": 0, "?unread=false": 1})
	})
	t.Run("once archived, only the archived box has it, under the same filters", func(t *testing.T) {
		got := f.patch(t, p, n.Ref, map[string]any{"archived": true})
		harness.Equal(t, "archiving keeps read", got, with(n, true, true))
		f.assertMatches(t, p, map[string]int{
			"": 0, "?box=inbox": 0, "?box=archived": 1,
			"?box=archived&severity=info": 1, "?box=archived&severity=warning": 0,
			"?box=archived&unread=false": 1, "?box=archived&unread=true": 0,
		})
	})
}

// assertMatches checks how many notifications each query of the list returns.
func (f *suite) assertMatches(t *testing.T, p person, want map[string]int) {
	t.Helper()
	got := map[string]int{}
	for query := range want {
		got[query] = len(f.list(t, p, query))
	}
	harness.Equal(t, "items per query", got, want)
}
