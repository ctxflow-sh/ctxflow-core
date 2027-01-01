//go:build integration

package alerts

import (
	"testing"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// silenceRule is the body of a rule "nothing received for more than 10 minutes".
func silenceRule(environmentID string) map[string]any {
	body := latencyRule(environmentID, "Nothing received")
	body["metric"], body["stat"], body["threshold"] = "ingest.silence", "minutes", 10
	return body
}

// assertMinutes checks a value of about 20 minutes of silence.
func assertMinutes(t *testing.T, got rule) {
	t.Helper()
	if v := harness.Deref(t, got.LastValue, "lastValue"); v < 19 || v > 22 {
		t.Errorf("lastValue is %v minutes, want about 20", v)
	}
}

// assertFired checks the first fire of a rule: API, rule row, episode and notice.
func (f *fixture) assertFired(t *testing.T, got rule) {
	t.Helper()
	assertOutcome(t, got, "firing", "breach")
	harness.Deref(t, got.OpenSince, "openSince")
	harness.Equal(t, "episode rows", episodeRows(t, got.ID), []episodeRow{{Open: true}})
	harness.Equal(t, "episodes listed", len(f.episodes(t, "?ruleId="+got.ID)), 1)
	f.assertNotice(t, 1, false)
}

// Decision "ingest.silence: no data is the breach".
func TestIngestSilence(t *testing.T) {
	t.Run("fires when nothing arrives in the window and resolves when data is back", func(t *testing.T) {
		f := newFixture(t, "alert-silence")
		f.turns(t, 1, fast)
		id := f.create(t, silenceRule(f.tenant.EnvironmentID)).ID
		assertOutcome(t, f.evaluate(t, id), "ok", "ok")
		harness.Equal(t, "episodes while data arrives", len(episodeRows(t, id)), 0)

		f.leaveWindow(t)
		got := f.evaluate(t, id)
		assertMinutes(t, got)
		f.assertFired(t, got)

		f.turns(t, 1, fast)
		f.evaluate(t, id)
		assertOutcome(t, f.evaluate(t, id), "ok", "ok")
		harness.Equal(t, "episode rows", episodeRows(t, id), []episodeRow{{EndReason: new("resolved")}})
		f.assertNotice(t, 1, true)
	})
	// Contract details: "with nothing ever received counts from the rule creation".
	t.Run("with nothing ever received it counts from the creation of the rule", func(t *testing.T) {
		f := newFixture(t, "alert-never")
		id := f.create(t, silenceRule(f.tenant.EnvironmentID)).ID
		assertOutcome(t, f.evaluate(t, id), "ok", "ok")
		harness.Equal(t, "episodes of a new rule", len(episodeRows(t, id)), 0)
		// by SQL: there is no clock route, and the API does not date a rule in the past
		harness.Exec(t, `update alert_rule set created_at = now() - interval '20 minutes' where id = $1`, id)
		got := f.evaluate(t, id)
		assertMinutes(t, got)
		f.assertFired(t, got)
	})
}

// passTime makes the open episode of a rule as old as if d had gone by since it started and since its last notice (by
// SQL: there is no clock route).
func passTime(t *testing.T, ruleID string, d time.Duration) {
	t.Helper()
	harness.Exec(t, `update alert_episode set started_at = started_at - make_interval(secs => $2),
		last_sent_at = last_sent_at - make_interval(secs => $2) where rule_id = $1 and ended_at is null`,
		ruleID, d.Seconds())
}

// Decision "repeatEvery off|1h|4h|24h (default off)"; "Record on fire (and on repeat)".
func TestRepeatEvery(t *testing.T) {
	for _, c := range []struct {
		name, every string
		// wait is the time that goes by between two passes; want are the occurrences after each wait.
		wait time.Duration
		want []int
	}{
		{"1h adds one occurrence per interval", "1h", 61 * time.Minute, []int{2, 3}},
		{"off by default adds nothing", "", 25 * time.Hour, []int{1, 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, "alert-repeat")
			body := latencyRule(f.tenant.EnvironmentID, "Slow turns")
			if c.every != "" {
				body["repeatEvery"] = c.every
			}
			id := f.create(t, body).ID
			f.turns(t, 3, slow)
			// pass evaluates and checks the occurrences of the one notice, of its one open episode.
			pass := func(occurrences int) {
				t.Helper()
				harness.Equal(t, "state", f.evaluate(t, id).State, "firing")
				f.assertNotice(t, occurrences, false)
				harness.Equal(t, "notification rows", harness.Rows[int](t,
					`select occurrences from notification where tenant_id = $1`, f.tenant.TenantID), []int{occurrences})
				harness.Equal(t, "episode rows", episodeRows(t, id), []episodeRow{{Open: true}})
			}
			pass(1)
			occurrences := 1
			for _, want := range c.want {
				pass(occurrences) // the interval has not gone by: nothing is added
				passTime(t, id, c.wait)
				pass(want)
				occurrences = want
			}
		})
	}
}

// Contract details: "with 0 model calls in the window the value is 0" and it can fire with "<".
func TestTokenSumWithoutModelCalls(t *testing.T) {
	f := newFixture(t, "alert-tokens")
	body := latencyRule(f.tenant.EnvironmentID, "Few tokens")
	body["metric"], body["stat"], body["comparator"], body["threshold"] = "model_calls.tokens", "sum", "<", 100
	delete(body, "minSamples")
	id := f.create(t, body).ID

	got := f.evaluate(t, id)
	harness.Equal(t, "lastValue", harness.Deref(t, got.LastValue, "lastValue"), float64(0))
	f.assertFired(t, got)
	harness.Equal(t, "row last_value", harness.Deref(t, rowOf(t, id).LastValue, "last_value"), float64(0))
	harness.Equal(t, "first value of the episode", f.episodes(t, "?ruleId="+id)[0].FirstValue, float64(0))
}
