package analytics

import (
	"context"
	"time"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/db"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// ToolStatsQuery is the window, the agent and the first tool of the page of the per-tool view.
type ToolStatsQuery struct {
	From, To time.Time
	Agent    string
	Offset   int
}

// ToolStats is, per tool in the window: the logical calls (a client and server pair counts once) with what they did
// (reads, writes, `unknown`), failures, median and p95 duration and the first endpoints and tables its operations reached.
// The model transport is left out. The window is on the arrival of the tool spans. Without tool calls (tools) the page says
// why and holds no tool.
func (s *Service) ToolStats(ctx context.Context, c tenant.Context, environmentID string, q ToolStatsQuery) (out ToolStatsPage, err error) {
	err = s.read(ctx, c, environmentID, func(ctx context.Context, tx db.TenantTx, env db.Environment) error {
		if err := s.requireAgent(ctx, tx, env, q.Agent, q.From, q.To); err != nil {
			return err
		}
		out, err = readToolStats(ctx, tx, env, q)
		return err
	})
	return out, err
}

func readToolStats(ctx context.Context, tx db.TenantTx, env db.Environment, q ToolStatsQuery) (ToolStatsPage, error) {
	window := AppliedWindow{From: wire.ISO(q.From), To: wire.ISO(q.To)}
	present, err := loadSignals(ctx, tx, env)
	if err != nil {
		return ToolStatsPage{}, err
	}
	if w := unavailableWhy([]Signal{SignalTools}, false, present, false); w != nil {
		return ToolStatsPage{Window: window, Items: []ToolStat{}, Unavailable: &w.reason}, nil
	}
	w := omissionWindow{From: env.RaiseToFloor(q.From), To: q.To}
	if q.Agent != "" {
		w.Agent = &q.Agent
	}
	var tools []toolRow
	var targets []targetRow
	err = withoutNestedLoops(ctx, tx, func() (err error) {
		tools, targets, err = loadToolStats(ctx, tx, env, w, q.Offset)
		return err
	})
	if err != nil {
		return ToolStatsPage{}, err
	}
	return toolStatsPageOf(window, q.Offset, tools, targets), nil
}
