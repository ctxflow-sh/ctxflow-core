//go:build integration

package analytics

import (
	"reflect"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

// signalCapability is a signal of GET .../capabilities: whether this version collects it, whether the environment
// sends it and what it unlocks.
type signalCapability struct {
	Signal         string           `json:"signal"`
	Present        bool             `json:"present"`
	FirstSeen      *string          `json:"firstSeen"`
	LastSeen       *string          `json:"lastSeen"`
	UnlockedBy     *string          `json:"unlockedBy"`
	Collected      bool             `json:"collected"`
	State          string           `json:"state"`
	StoppedDaysAgo *int             `json:"stoppedDaysAgo"`
	EmitsOnChange  bool             `json:"emitsOnChange"`
	DocsPath       *string          `json:"docsPath"`
	Unlocks        []map[string]any `json:"unlocks"`
}

// capabilities is the signals of an environment.
type capabilities struct {
	Signals []signalCapability `json:"signals"`
}

// signalOf is the signal of the capabilities; the test fails when it has none.
func (c capabilities) signalOf(t *testing.T, signal string) signalCapability {
	t.Helper()
	return harness.Find(t, c.Signals, "signal "+signal, func(s signalCapability) bool { return s.Signal == signal })
}

// unlocksView reports whether the signal unlocks the view with the id, with this exact label.
func (s signalCapability) unlocksView(id, label string) bool {
	want := map[string]any{"kind": "view", "id": id, "label": label}
	for _, u := range s.Unlocks {
		if reflect.DeepEqual(u, want) {
			return true
		}
	}
	return false
}

// unlocksID reports whether the signal unlocks something with the id.
func (s signalCapability) unlocksID(id string) bool {
	for _, u := range s.Unlocks {
		if u["id"] == id {
			return true
		}
	}
	return false
}

// signalState is the part of a signal that the state cases compare.
type signalState struct {
	State          string
	StoppedDaysAgo *int
}

// stateOf is the signalState of a signal.
func stateOf(s signalCapability) signalState { return signalState{s.State, s.StoppedDaysAgo} }

// capabilitiesSuite is the server and the fixtures of the capabilities.
type capabilitiesSuite struct {
	s *harness.Server
	neverFixtures
}

// read reads the capabilities of the account.
func (c *capabilitiesSuite) read(t *testing.T, a dataAccount) capabilities {
	t.Helper()
	return harness.OK[capabilities](t, harness.Get(t, c.s, a.cred, a.tenant.API()+"/capabilities"))
}

func TestCapabilities(t *testing.T) {
	t.Parallel()
	c := &capabilitiesSuite{s: harness.StartServer(t)}
	t.Run("says what each signal is, whether this version collects it and what it unlocks", c.catalog)
	t.Run("marks identity to item content hash as stopped when they were last seen over 7 days before the last turn", c.stopped)
	t.Run("keeps a signal active when its last event is within 7 days of the last turn", c.recent)
	t.Run("never marks index writes or source reads as stopped: index and source events arrive only on changes", c.eventsNeverStop)
}

func (c *capabilitiesSuite) catalog(t *testing.T) {
	a := account(t, "caps-a")
	harness.IngestOK(t, c.s, a.tenant.Secret, c.indexBody(neverIndexEvents()))
	harness.IngestOK(t, c.s, a.tenant.Secret, c.retrievalBody(t, "c1", "10:00:00", retrievalDay, ""))
	caps := c.read(t, a)
	harness.Equal(t, "signals", harness.Pluck(caps.Signals, func(s signalCapability) string { return s.Signal }), []string{
		"agent-turns", "identity", "tools", "retrieval-ids", "item-metadata", "item-hash", "usage", "ingestion", "index-writes", "source-reads", "target-system",
	})

	// The fields that were already there keep their meaning.
	turns := caps.signalOf(t, "agent-turns")
	harness.Equal(t, "agent-turns", [4]any{turns.Present, turns.State, turns.Collected, harness.Deref(t, turns.LastSeen, "lastSeen")},
		[4]any{true, "active", true, harness.ScenarioDay + "T09:59:59.000Z"})
	if turns.UnlockedBy != nil || turns.DocsPath != nil || turns.StoppedDaysAgo != nil {
		t.Errorf("agent-turns: unlockedBy %v, docsPath %v, stoppedDaysAgo %v, want none", turns.UnlockedBy, turns.DocsPath, turns.StoppedDaysAgo)
	}

	indexWrites := caps.signalOf(t, "index-writes")
	harness.Equal(t, "index-writes", [4]any{indexWrites.Present, indexWrites.State, indexWrites.Collected, indexWrites.EmitsOnChange}, [4]any{true, "active", true, true})
	if indexWrites.UnlockedBy != nil {
		t.Errorf("index-writes: unlockedBy %q, want none", *indexWrites.UnlockedBy)
	}
	if indexWrites.StoppedDaysAgo != nil {
		t.Errorf("index-writes: stoppedDaysAgo %d, want none", *indexWrites.StoppedDaysAgo)
	}
	if !indexWrites.unlocksView("never-retrieved", "Never retrieved") {
		t.Errorf("index-writes does not unlock the view never-retrieved: %+v", indexWrites.Unlocks)
	}

	retrievalIDs := caps.signalOf(t, "retrieval-ids")
	if !retrievalIDs.unlocksView("never-retrieved", "Never retrieved") || !retrievalIDs.unlocksID("stale-context") {
		t.Errorf("retrieval-ids unlocks %+v, want never-retrieved and stale-context", retrievalIDs.Unlocks)
	}

	// Collected but never seen: the integration and the guide section.
	sourceReads := caps.signalOf(t, "source-reads")
	harness.Equal(t, "source-reads", [7]any{sourceReads.Present, sourceReads.State, sourceReads.Collected, sourceReads.FirstSeen, sourceReads.LastSeen, sourceReads.EmitsOnChange, sourceReads.DocsPath},
		[7]any{false, "never_seen", true, (*string)(nil), (*string)(nil), true, new(ingestionGuide)})
	harness.AssertSubstring(t, "source-reads unlockedBy", sourceReads.UnlockedBy, "ingest.parse")
	if !sourceReads.unlocksID("stale-context") {
		t.Errorf("source-reads unlocks %+v, want stale-context", sourceReads.Unlocks)
	}

	// usage, ingestion and target system are never recorded by this version: no unlock that cannot happen.
	for _, id := range []string{"usage", "ingestion", "target-system"} {
		s := caps.signalOf(t, id)
		harness.Equal(t, id, [4]any{s.Present, s.State, s.Collected, s.DocsPath}, [4]any{false, "not_collected", false, (*string)(nil)})
		if s.StoppedDaysAgo != nil {
			t.Errorf("%s: stoppedDaysAgo %d, want none", id, *s.StoppedDaysAgo)
		}
		harness.AssertSubstring(t, id+" unlockedBy", s.UnlockedBy, "Not collected by this version")
	}
}

func (c *capabilitiesSuite) stopped(t *testing.T) {
	a := account(t, "caps-stopped")
	// Turn 1 (two weeks before the scenario day) has identity, a tool call and a retrieval; turn 2 (on it) is an agent span only.
	harness.IngestOK(t, c.s, a.tenant.Secret, c.retrievalBody(t, "c1", "10:00:00", harness.Day(-14), ""))
	harness.IngestOK(t, c.s, a.tenant.Secret, c.agentOnlyBody(harness.ScenarioDay))
	caps := c.read(t, a)
	harness.Equal(t, "agent-turns", stateOf(caps.signalOf(t, "agent-turns")), signalState{"active", nil})
	for _, id := range []string{"identity", "tools", "retrieval-ids"} {
		s := caps.signalOf(t, id)
		// Turn 2 starts 14 days and 1 s after turn 1: 14 whole days.
		harness.Equal(t, id, [4]any{s.Present, s.State, s.Collected, harness.Deref(t, s.LastSeen, "lastSeen")}, [4]any{true, "stopped", true, harness.Day(-14) + "T09:59:59.000Z"})
		harness.Equal(t, id+" stoppedDaysAgo", harness.Deref(t, s.StoppedDaysAgo, "stoppedDaysAgo"), 14)
		// Still present (the metrics keep their availability): unlockedBy stays null, as before.
		if s.UnlockedBy != nil {
			t.Errorf("%s: unlockedBy %q, want none", id, *s.UnlockedBy)
		}
	}
	harness.Equal(t, "docsPath of tools", caps.signalOf(t, "tools").DocsPath, new(retrievalGuide))
	// Never sent: not stopped.
	metadata := caps.signalOf(t, "item-metadata")
	harness.Equal(t, "item-metadata", [2]any{metadata.Present, stateOf(metadata)}, [2]any{false, signalState{"never_seen", nil}})
}

func (c *capabilitiesSuite) recent(t *testing.T) {
	a := account(t, "caps-recent")
	harness.IngestOK(t, c.s, a.tenant.Secret, c.retrievalBody(t, "c1", "10:00:00", harness.Day(-5), ""))
	harness.IngestOK(t, c.s, a.tenant.Secret, c.agentOnlyBody(harness.ScenarioDay))
	caps := c.read(t, a)
	for _, id := range []string{"identity", "tools", "retrieval-ids"} {
		s := caps.signalOf(t, id)
		harness.Equal(t, id, stateOf(s), signalState{"active", nil})
		if s.UnlockedBy != nil {
			t.Errorf("%s: unlockedBy %q, want none", id, *s.UnlockedBy)
		}
	}
}

func (c *capabilitiesSuite) eventsNeverStop(t *testing.T) {
	a := account(t, "caps-events")
	harness.IngestOK(t, c.s, a.tenant.Secret, c.indexBody(neverIndexEvents()))
	harness.IngestOK(t, c.s, a.tenant.Secret, c.agentOnlyBody(harness.Day(36)))
	// Its last event is 36 days before the last turn.
	harness.Equal(t, "index-writes", stateOf(c.read(t, a).signalOf(t, "index-writes")), signalState{"active", nil})
}
