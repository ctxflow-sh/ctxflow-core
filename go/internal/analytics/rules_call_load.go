package analytics

import (
	"cmp"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/collation"
)

// The tool calls and the app calls of a range: in total, per day and per tool or protocol.

// maxLoadTools is the most tool rows a read lists.
const maxLoadTools = 50

const (
	appCallGuide      = docsOrigin + "/instrument/integrations/#http-and-database-calls"
	noteNoAppCalls    = "No HTTP, database or MCP call in this range"
	appCallUnlock     = "HTTP, database or MCP call spans (ctxflow.call.protocol, or the OpenTelemetry HTTP and database instrumentation)"
	noteNoToolLatency = "No tool call in this range has a start time and an end time that is not before it"
	noteNoAppLatency  = "No app call in this range has a start time and an end time that is not before it"
)

// callGroupReading is the calls of one group: of a name (byName), of a day (byDay) or of neither.
type callGroupReading struct {
	byName, byDay bool
	name, day     string
	calls         int
	latency       latencyReading
}

// LoadDay is the calls of one UTC day.
type LoadDay struct {
	Day     string
	Calls   int
	Latency *Latency
}

// LoadGroup is the calls of one tool or protocol.
type LoadGroup struct {
	Name    string
	Calls   int
	Latency *Latency
}

// LoadTotals is the calls of a range. StartedOutside is the calls no day shows: they start on a day outside the range.
type LoadTotals struct {
	Calls          Figure[int]
	StartedOutside int
	Latency        Figure[Latency]
	Days           []LoadDay
}

// ToolCallLoad is the tool calls of a range. MoreTools is the tools past the ones listed.
type ToolCallLoad struct {
	LoadTotals
	Tools     []LoadGroup
	MoreTools int
	// Failed is the failed calls over all of them, as Health counts them.
	Failed Figure[Ratio]
}

// AppCallLoad is the app calls of a range.
type AppCallLoad struct {
	LoadTotals
	Protocols []LoadGroup
}

// splitCallGroups splits the readings into the total, the days, oldest first, and the groups, most calls first and then
// by name. The calls with no day are the ones that started outside the range.
func splitCallGroups(readings []callGroupReading) (total callGroupReading, out LoadTotals, groups []LoadGroup) {
	out.Days, groups = []LoadDay{}, []LoadGroup{}
	for _, r := range readings {
		switch {
		case r.byName:
			groups = append(groups, LoadGroup{Name: r.name, Calls: r.calls, Latency: latencyOf(r.calls, r.latency)})
		case r.byDay && r.day == "":
			out.StartedOutside = r.calls
		case r.byDay:
			out.Days = append(out.Days, LoadDay{Day: r.day, Calls: r.calls, Latency: latencyOf(r.calls, r.latency)})
		default:
			total = r
		}
	}
	slices.SortFunc(out.Days, func(a, b LoadDay) int { return cmp.Compare(a.Day, b.Day) })
	slices.SortFunc(groups, func(a, b LoadGroup) int {
		return cmp.Or(cmp.Compare(b.Calls, a.Calls), collation.Compare(a.Name, b.Name))
	})
	return total, out, groups
}

// loadFigures sets the figures of the calls of a range that has some.
func (t *LoadTotals) loadFigures(total callGroupReading, noLatency, carried string) {
	t.Calls = available(total.calls)
	t.Latency = coveredFigure(latencyOf(total.calls, total.latency), total.latency.measured, total.calls, noLatency, carried, nil, nil)
}

// noFigures sets the figures of a range with no calls to show, with why and what unlocks them.
func (t *LoadTotals) noFigures(reason string, unlockedBy, docsPath *string) {
	t.Calls = unavailable[int](reason, unlockedBy, docsPath)
	t.Latency = unavailable[Latency](reason, unlockedBy, docsPath)
}

// toolCallLoadOf arranges the readings of the tool calls; why is why they cannot be shown, nil when they can.
func toolCallLoadOf(why *unavailability, readings []callGroupReading) ToolCallLoad {
	if why != nil {
		out := ToolCallLoad{Days: []LoadDay{}, Tools: []LoadGroup{}}
		out.noFigures(why.reason, why.unlockedBy, nil)
		return out
	}
	total, totals, tools := splitCallGroups(readings)
	out := ToolCallLoad{LoadTotals: totals, Tools: tools[:min(len(tools), maxLoadTools)]}
	out.MoreTools = len(tools) - len(out.Tools)
	if total.calls == 0 {
		out.noFigures(noteNoToolCalls, nil, nil)
		return out
	}
	out.loadFigures(total, noteNoToolLatency, "Latency is measured for tool calls:")
	return out
}

// appCallLoadOf arranges the readings of the app calls.
func appCallLoadOf(readings []callGroupReading) AppCallLoad {
	total, totals, protocols := splitCallGroups(readings)
	out := AppCallLoad{LoadTotals: totals, Protocols: protocols}
	if total.calls == 0 {
		out.noFigures(noteNoAppCalls, new(appCallUnlock), new(appCallGuide))
		return out
	}
	out.loadFigures(total, noteNoAppLatency, "Latency is measured for app calls:")
	return out
}
