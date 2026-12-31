//go:build integration

package alerts

import (
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// assertNotice checks the alert notification of the fixture: AC4, visible to org members with the severity of the rule,
// environment scope.
func (f *fixture) assertNotice(t *testing.T, occurrences int, resolved bool) notice {
	t.Helper()
	n := f.notice(t)
	harness.Equal(t, "severity, scope", [2]string{n.Severity, n.Scope}, [2]string{"critical", "environment"})
	harness.Equal(t, "environmentId", harness.Deref(t, n.EnvironmentID, "environmentId"), f.tenant.EnvironmentID)
	harness.Equal(t, "occurrences, resolved", [2]any{n.Occurrences, n.ResolvedAt != nil}, [2]any{occurrences, resolved})
	return n
}

// assertOutcome checks the state of the rule in the API and the outcome in the database.
func assertOutcome(t *testing.T, got rule, state, outcome string) {
	t.Helper()
	harness.Equal(t, "state", got.State, state)
	harness.Equal(t, "last_outcome", harness.Deref(t, rowOf(t, got.ID).LastOutcome, "last_outcome"), outcome)
	harness.Deref(t, got.LastEvaluatedAt, "lastEvaluatedAt")
}

// AC4 and decision "resolve after 2 consecutive clean evaluations"; a new fire reopens the same notice.
func TestFireAndResolve(t *testing.T) {
	f := newFixture(t, "alert-fire")
	id := f.create(t, latencyRule(f.tenant.EnvironmentID, "Slow turns")).ID
	outsider := newFixture(t, "alert-outsider")

	f.turns(t, 3, slow)
	got := f.evaluate(t, id)
	assertOutcome(t, got, "firing", "breach")
	harness.Equal(t, "lastValue", harness.Deref(t, got.LastValue, "lastValue"), float64(slow))
	harness.Deref(t, got.OpenSince, "openSince")
	harness.Equal(t, "episode rows", episodeRows(t, id), []episodeRow{{Open: true}})
	first := harness.Only(t, f.episodes(t, "?environmentId="+f.tenant.EnvironmentID), "episodes")
	harness.Equal(t, "values", [3]float64{first.FirstValue, first.LastValue, first.WorstValue}, [3]float64{slow, slow, slow})
	harness.Equal(t, "ruleId, endedAt, silenced", [3]any{first.RuleID, first.EndedAt == nil, first.Silenced}, [3]any{id, true, false})
	ref := f.assertNotice(t, 1, false).Ref
	harness.Equal(t, "notices of another organization", len(notices(t, outsider.s, outsider.owner)), 0)

	f.leaveWindow(t)
	f.turns(t, 3, fast)
	got = f.evaluate(t, id)
	harness.Equal(t, "after one clean evaluation: state, episode",
		[2]any{got.State, episodeRows(t, id)[0].Open}, [2]any{"firing", true})
	f.assertNotice(t, 1, false)
	got = f.evaluate(t, id)
	assertOutcome(t, got, "ok", "ok")
	harness.Equal(t, "lastValue, openSince null", [2]any{harness.Deref(t, got.LastValue, "lastValue"), got.OpenSince == nil},
		[2]any{float64(fast), true})
	harness.Equal(t, "episode rows", episodeRows(t, id), []episodeRow{{EndReason: new("resolved")}})
	f.assertNotice(t, 1, true)

	f.leaveWindow(t)
	f.turns(t, 3, slow)
	assertOutcome(t, f.evaluate(t, id), "firing", "breach")
	harness.Equal(t, "episode rows", episodeRows(t, id), []episodeRow{{EndReason: new("resolved")}, {Open: true}})
	again := f.assertNotice(t, 2, false)
	harness.Equal(t, "the same notice, unread", [2]any{again.Ref, again.Read}, [2]any{ref, false})
}

// AC5 and decision "no data: outcome no_data; does not fire and does not resolve; an open episode stays open".
func TestNoDataAndMinSamples(t *testing.T) {
	f := newFixture(t, "alert-nodata")
	id := f.create(t, latencyRule(f.tenant.EnvironmentID, "Slow turns")).ID
	quiet := func(t *testing.T) {
		t.Helper()
		assertOutcome(t, f.evaluate(t, id), "no_data", "no_data")
		harness.Equal(t, "episodes", len(episodeRows(t, id)), 0)
		harness.Equal(t, "notices", len(notices(t, f.s, f.viewer)), 0)
	}
	// stays evaluates twice, more than the two clean passes that would resolve.
	stays := func(t *testing.T) {
		t.Helper()
		f.evaluate(t, id)
		got := f.evaluate(t, id)
		harness.Equal(t, "state, last_outcome", [2]string{got.State, *rowOf(t, id).LastOutcome}, [2]string{"firing", "no_data"})
		harness.Equal(t, "episode rows", episodeRows(t, id), []episodeRow{{Open: true}})
		f.assertNotice(t, 1, false)
	}

	t.Run("no data does not fire", quiet)
	t.Run("fewer than minSamples does not fire, however slow", func(t *testing.T) {
		f.turns(t, 2, slow)
		quiet(t)
	})
	t.Run("minSamples reached fires", func(t *testing.T) {
		f.turns(t, 1, slow)
		assertOutcome(t, f.evaluate(t, id), "firing", "breach")
		f.assertNotice(t, 1, false)
	})
	t.Run("no data does not resolve", func(t *testing.T) {
		f.leaveWindow(t)
		stays(t)
	})
	t.Run("fewer than minSamples does not resolve, however fast", func(t *testing.T) {
		f.turns(t, 2, fast)
		stays(t)
	})
}
