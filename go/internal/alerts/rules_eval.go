package alerts

import "time"

// progress is where the evaluation of a rule stands: its open episode, nil when there is none, and the clean
// evaluations in a row.
type progress struct {
	open     *AlertEpisode
	okStreak int32
}

// step is what one evaluation changes. episode is nil when no episode is written; started says that it is new. notify
// writes the notice of the episode and resolve ends it.
type step struct {
	episode         *AlertEpisode
	started         bool
	notify, resolve bool
	// repeat says that the notice was already written once for the episode.
	repeat   bool
	okStreak int32
}

// event is what the channels of the rule are told at now, "" for nothing. A resolution is told only when the breach
// was, and a silenced rule tells nothing.
func (s step) event(rule AlertRule, now time.Time) string {
	switch {
	case s.notify && s.repeat:
		return eventRepeat
	case s.notify:
		return eventFiring
	case s.resolve && s.episode.LastSentAt != nil && !silenced(rule.SilencedUntil, now):
		return eventResolved
	}
	return ""
}

// advance applies a verdict to a rule. A verdict with no data changes nothing but breaks the run of clean ones.
func advance(rule AlertRule, p progress, v verdict, now time.Time) step {
	switch v.outcome {
	case OutcomeBreach:
		return breach(rule, p.open, *v.value, now)
	case OutcomeOK:
		return clean(p, *v.value, now)
	}
	return step{}
}

// breach opens an episode, or keeps the open one going: its notice is written when it was never sent, or again after
// the repeat of the rule. A silenced rule writes none.
func breach(rule AlertRule, open *AlertEpisode, value float64, now time.Time) step {
	quiet := silenced(rule.SilencedUntil, now)
	out := step{}
	if open == nil {
		out.started = true
		out.episode = &AlertEpisode{StartedAt: now, FirstValue: value, LastValue: value, WorstValue: value, Silenced: quiet}
	} else {
		episode := *open
		episode.LastValue, episode.WorstValue = value, worse(episode.WorstValue, value, rule.Comparator)
		out.episode = &episode
	}
	if !quiet && due(out.episode.LastSentAt, rule.RepeatSeconds, now) {
		out.notify, out.repeat = true, out.episode.LastSentAt != nil
		out.episode.LastSentAt = &now
	}
	return out
}

// due is whether a notice is to be written: none was, or the repeat of the rule has passed.
func due(lastSent *time.Time, repeat *int32, now time.Time) bool {
	if lastSent == nil {
		return true
	}
	return repeat != nil && now.Sub(*lastSent) >= time.Duration(*repeat)*time.Second
}

// clean counts a clean evaluation of an open episode, and resolves it at the second in a row.
func clean(p progress, value float64, now time.Time) step {
	if p.open == nil {
		return step{}
	}
	episode := *p.open
	episode.LastValue = value
	out := step{episode: &episode, okStreak: p.okStreak + 1}
	if out.okStreak >= resolveAfter {
		episode.EndedAt, episode.EndReason = &now, new(EndResolved)
		out.resolve, out.okStreak = true, 0
	}
	return out
}
