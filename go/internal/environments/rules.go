package environments

import "time"

// The states of the ingest of an environment, in priority order: a pending key rejection, no live key and no data, then
// the state of the agent.
const (
	stateRejected  = "rejected"
	stateWaiting   = "waiting"
	stateNoKey     = "no_key"
	stateSilent    = "silent"
	stateReceiving = "receiving"
)

const (
	// silentAfter is how long without an event makes a side silent.
	silentAfter = 24 * time.Hour
	// recentRejection is how long a rejection says why data is missing now.
	recentRejection = time.Hour
	// stoppedAfter is how long a signal is silent while turns keep arriving before it counts as stopped.
	stoppedAfter = 7 * 24 * time.Hour
	day          = 24 * time.Hour
)

// Signal ids, as the signals read and the API name them.
const (
	signalAgentTurns  = "agent-turns"
	signalIdentity    = "identity"
	signalTools       = "tools"
	signalRetrievalID = "retrieval-ids"
	signalItemMeta    = "item-metadata"
	signalItemHash    = "item-hash"
	signalIndexWrites = "index-writes"
	signalSourceReads = "source-reads"
)

// stoppable are the agent-side signals that can be stopped, in order, with their names.
var stoppable = []struct{ id, name string }{
	{signalIdentity, "Identity"},
	{signalTools, "Tools"},
	{signalRetrievalID, "Retrieval with IDs"},
	{signalItemMeta, "Item metadata"},
	{signalItemHash, "Item content hash"},
}

// Kinds of environment.
const (
	kindDevelopment = "development"
	kindStaging     = "staging"
	kindProduction  = "production"
	kindOther       = "other"
)

// kindOf is the kind of an environment from its slug (dev, staging and prod are the defaults of every project).
func kindOf(slug string) string {
	switch slug {
	case "dev":
		return kindDevelopment
	case "staging":
		return kindStaging
	case "prod":
		return kindProduction
	}
	return kindOther
}

// keySummary is a key as far as the status of an environment needs it.
type keySummary struct {
	id             string
	name           string
	lastUsedAt     *time.Time
	revokedAt      *time.Time
	lastRejectedAt *time.Time
	rejectionWhy   *string
}

// side is the state of one side of the ingest (the agent or the ingestion).
type side struct {
	state       string
	lastEventAt *time.Time
}

// stoppedSignal is an agent-side signal that stopped while turns keep arriving.
type stoppedSignal struct {
	signal  string
	name    string
	daysAgo int
}

// rejection is the newest pending rejection of a key.
type rejection struct {
	at      time.Time
	reason  string
	keyID   string
	keyName string
}

// status is the ingest status of an environment.
type status struct {
	kind       string
	state      string
	agent      side
	ingestion  *side
	rejection  *rejection
	stopped    []stoppedSignal
	activeKeys int
}

// ms is t at the precision of the wire (milliseconds), so that times compare as the clients see them.
func ms(t time.Time) time.Time { return t.Truncate(time.Millisecond) }

func sideOf(last *time.Time, now time.Time) side {
	if last == nil {
		return side{state: stateWaiting}
	}
	state := stateReceiving
	if now.Sub(ms(*last)) > silentAfter {
		state = stateSilent
	}
	return side{state: state, lastEventAt: last}
}

// newest is the newest of the times of the signals seen, or nil when none was.
func newest(seen map[string]time.Time, signals ...string) *time.Time {
	var out *time.Time
	for _, s := range signals {
		if t, ok := seen[s]; ok && (out == nil || ms(t).After(ms(*out))) {
			t := t
			out = &t
		}
	}
	return out
}

// pendingRejection is the last rejection of a key that still matters: after the key's last accepted request (a key
// that works again is not a problem) and not older than recentRejection.
func pendingRejection(k keySummary, now time.Time) *rejection {
	if k.lastRejectedAt == nil || k.rejectionWhy == nil {
		return nil
	}
	at := ms(*k.lastRejectedAt)
	if k.lastUsedAt != nil && !ms(*k.lastUsedAt).Before(at) {
		return nil
	}
	if now.Sub(at) > recentRejection {
		return nil
	}
	return &rejection{at: at, reason: *k.rejectionWhy, keyID: k.id, keyName: k.name}
}

// stoppedSignals are the signals identity to item content hash seen and then silent for over a week while turns keep arriving.
func stoppedSignals(seen map[string]time.Time) []stoppedSignal {
	turns, ok := seen[signalAgentTurns]
	if !ok {
		return nil
	}
	var out []stoppedSignal
	for _, s := range stoppable {
		last, ok := seen[s.id]
		if !ok {
			continue
		}
		if silent := ms(turns).Sub(ms(last)); silent > stoppedAfter {
			out = append(out, stoppedSignal{signal: s.id, name: s.name, daysAgo: int(silent / day)})
		}
	}
	return out
}

// statusOf derives the ingest status of an environment from its keys and the signals seen in it, at now. A caller that
// may not read keys is not told which key was rejected: the keys come with their rejections cleared.
func statusOf(slug string, keys []keySummary, seen map[string]time.Time, canReadKeys bool, now time.Time) status {
	agent := sideOf(newest(seen, signalAgentTurns), now)
	var ingestion *side
	if last := newest(seen, signalIndexWrites, signalSourceReads); last != nil {
		s := sideOf(last, now)
		ingestion = &s
	}
	active := 0
	var worst *rejection
	for _, k := range keys {
		if k.revokedAt == nil {
			active++
		}
		if !canReadKeys {
			continue
		}
		if r := pendingRejection(k, now); r != nil && (worst == nil || r.at.After(worst.at)) {
			worst = r
		}
	}
	state := agent.state
	switch {
	case worst != nil:
		state = stateRejected
	case active == 0 && agent.lastEventAt == nil && ingestion == nil:
		state = stateNoKey
	}
	return status{
		kind: kindOf(slug), state: state, agent: agent, ingestion: ingestion, rejection: worst,
		stopped: stoppedSignals(seen), activeKeys: active,
	}
}

// canReadKeys reports whether the role may read API keys: only then does the status say which key was rejected. Every
// role of an organization may.
func canReadKeys(role string) bool {
	switch role {
	case "owner", "admin", "member", "viewer":
		return true
	}
	return false
}
