//go:build integration

package analytics

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/ctxflow-sh/ctxflow-core/go/integration/harness"
)

type neighboursSuite struct {
	s      *harness.Server
	w      *harness.World
	env    string
	viewer harness.Credential
}

func TestTurnNeighbours(t *testing.T) {
	t.Parallel()
	n := &neighboursSuite{s: harness.StartServer(t)}
	n.w = harness.SeedWorld(t, n.s)
	n.env = n.w.A.Tenant.EnvironmentID
	n.viewer = n.w.A.As(harness.RoleViewer)
	// The LLM call of T1 exists twice: tokens 999/999 first, then 100/20.
	harness.IngestChunkScenario(t, n.s, n.w.A.Tenant)

	t.Run("returns the exact turns, in conversation order", n.exactTurns)
	t.Run("gives each turn its position, tokens (latest version of the LLM call), model and status", n.turnFacts)
	t.Run("is 404 for a turn that is not in the environment, and 400 for a radius out of 1..20", n.errors)
}

func (n *neighboursSuite) exactTurns(t *testing.T) {
	for _, c := range []struct {
		name     string
		turn     int
		radius   int
		expected []int
	}{
		{"T2 with radius 1", harness.ChunkTurn2, 1, []int{harness.ChunkTurn1, harness.ChunkTurn2, harness.ChunkTurn3}},
		{"T1 with radius 20", harness.ChunkTurn1, 20, []int{harness.ChunkTurn1, harness.ChunkTurn2, harness.ChunkTurn3}},
		{"T3 with radius 1", harness.ChunkTurn3, 1, []int{harness.ChunkTurn2, harness.ChunkTurn3}},
		{"T1 with radius 1", harness.ChunkTurn1, 1, []int{harness.ChunkTurn1, harness.ChunkTurn2}},
		{"T2 with the default radius", harness.ChunkTurn2, 0, []int{harness.ChunkTurn1, harness.ChunkTurn2, harness.ChunkTurn3}},
		{"T4, alone in its conversation", harness.ChunkTurn4, 5, []int{harness.ChunkTurn4}},
	} {
		t.Run(c.name, func(t *testing.T) {
			before := harness.SnapshotTenant(t, n.w.A.Tenant.TenantID)
			var want []string
			for _, turn := range c.expected {
				want = append(want, harness.TurnRef(turn))
			}
			harness.Equal(t, "turns", harness.TurnRefs(harness.ReadNeighbours(t, n.s, n.viewer, n.env, c.turn, c.radius)), want)
			harness.AssertUnchanged(t, n.w.A.Tenant.TenantID, before)
		})
	}
}

func (n *neighboursSuite) turnFacts(t *testing.T) {
	row := func(turn, seq, in, out int) harness.TurnSummary {
		return harness.TurnSummary{
			Ref: harness.TurnRef(turn), Seq: &seq, TraceID: harness.ScenarioTraceID(turn), TokensIn: &in, TokensOut: &out,
			Model: new("gpt-4o"), Status: new("ok"),
		}
	}
	harness.Equal(t, "turns", harness.ReadNeighbours(t, n.s, n.viewer, n.env, harness.ChunkTurn2, 1), []harness.TurnSummary{
		row(harness.ChunkTurn1, 1, 100, 20), row(harness.ChunkTurn2, 2, 50, 10), row(harness.ChunkTurn3, 3, 30, 5),
	})
}

func (n *neighboursSuite) errors(t *testing.T) {
	owner := n.w.A.As(harness.RoleOwner)
	path := "/api/v1/environments/" + n.env + "/turns/"
	missing := harness.Get(t, n.s, owner, path+harness.TurnRef(harness.ActionTurn1)+"/neighbours")
	if missing.Status != http.StatusNotFound {
		t.Errorf("a turn that is not in the environment -> %d, want 404: %s", missing.Status, missing.Body)
	}
	for _, radius := range []int{0, 21} {
		r := harness.Get(t, n.s, owner, path+harness.TurnRef(harness.ChunkTurn2)+"/neighbours?radius="+strconv.Itoa(radius))
		if r.Status != http.StatusBadRequest {
			t.Errorf("radius %d -> %d, want 400: %s", radius, r.Status, r.Body)
		}
	}
}
