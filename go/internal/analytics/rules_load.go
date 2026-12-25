package analytics

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/collation"
)

// The load of an environment: its turns and its model calls, per day and over the whole range. A unit that lacks a
// signal is counted and left out of that figure; a figure no unit carries is unavailable or null, never 0.

// maxLoadModels is the most model rows a read lists.
const maxLoadModels = 50

const (
	modelCallGuide    = docsOrigin + "/instrument/agent-turns/#model-calls-tokens-and-model"
	noteNoModelCalls  = "No model call in this range"
	modelCallUnlock   = "Model call spans with gen_ai.operation.name set to chat, text_completion or generate_content"
	usageUnlock       = "Token usage on the model call spans (gen_ai.usage.input_tokens and gen_ai.usage.output_tokens)"
	noteNoTurnLatency = "No turn in this range has a start time and an end time that is not before it"
	noteNoCallLatency = "No model call in this range has a start time and an end time that is not before it"
	noteNoCallTokens  = "No model call in this range reports token usage"
)

// Latency is the durations of the units that carry a start and an end time.
type Latency struct {
	Measured int     `json:"measured" doc:"Units with a duration."`
	Of       int     `json:"of" doc:"Units counted."`
	MinMs    float64 `json:"minMs"`
	AvgMs    float64 `json:"avgMs"`
	MaxMs    float64 `json:"maxMs"`
	P95Ms    float64 `json:"p95Ms"`
	P99Ms    float64 `json:"p99Ms"`
}

// Tokens is the token usage of the calls that report it.
type Tokens struct {
	Measured int  `json:"measured" doc:"Calls that report token usage."`
	Of       int  `json:"of" doc:"Calls counted."`
	In       *int `json:"in" nullable:"true" doc:"Null when no call reports input tokens."`
	Out      *int `json:"out" nullable:"true" doc:"Null when no call reports output tokens."`
}

// latencyReading is the duration aggregate of a group of units; the figures hold only when measured is above 0.
type latencyReading struct {
	measured                int
	min, avg, max, p95, p99 float64
}

// latencyReadingOf is the duration aggregate as a statement returns it.
func latencyReadingOf(measured int64, minMs, avgMs, maxMs, p95Ms, p99Ms float64) latencyReading {
	return latencyReading{measured: int(measured), min: minMs, avg: avgMs, max: maxMs, p95: p95Ms, p99: p99Ms}
}

// tokensReading is the token aggregate of a group of calls: how many report usage, and each side with how many report it.
type tokensReading struct {
	measured, withIn, in, withOut, out int
}

// turnReading is the turns of one day, or of the whole range (isTotal); with a dim, those of one agent or service
// (key, name).
type turnReading struct {
	isTotal bool
	dim     string
	key     *string
	name    *string
	day     string
	turns   int
	latency latencyReading
}

// callReading is the calls of one group: of a provider and model (byModel), of a day (byDay), of both or of neither;
// or of one agent or service (byGroup), over the range or on a day.
type callReading struct {
	byModel, byDay      bool
	byGroup             bool
	groupKey, groupName *string
	day                 string
	provider, model     *string
	calls               int
	latency             latencyReading
	tokens              tokensReading
}

// latencyOf is the latency of `of` units; nil when none is measured.
func latencyOf(of int, r latencyReading) *Latency {
	if r.measured == 0 {
		return nil
	}
	return &Latency{Measured: r.measured, Of: of, MinMs: r.min, AvgMs: r.avg, MaxMs: r.max, P95Ms: r.p95, P99Ms: r.p99}
}

// tokensOf is the token usage of `of` calls; nil when none reports it.
func tokensOf(of int, r tokensReading) *Tokens {
	if r.measured == 0 {
		return nil
	}
	out := &Tokens{Measured: r.measured, Of: of}
	if r.withIn > 0 {
		out.In = &r.in
	}
	if r.withOut > 0 {
		out.Out = &r.out
	}
	return out
}

// coveredFigure is a figure over the units that carry a signal: unavailable when there is no value, partial when only
// some of the units carry it.
func coveredFigure[T any](value *T, measured, of int, none, carried string, unlockedBy, docsPath *string) Figure[T] {
	switch {
	case value == nil:
		return unavailable[T](none, unlockedBy, docsPath)
	case measured < of:
		return partial(*value, fmt.Sprintf("%s %d of %d", carried, measured, of), unlockedBy, docsPath)
	}
	return available(*value)
}

// TurnDayLoad is the turns of one UTC day.
type TurnDayLoad struct {
	Day     string
	Turns   int
	Latency *Latency
}

// TurnLoad is the turns of a range. StartedOutside is the turns no day shows: they start on a day outside the range.
type TurnLoad struct {
	Turns          int
	StartedOutside int
	Latency        Figure[Latency]
	Days           []TurnDayLoad
	Agents         LoadSlices
	Services       LoadSlices
}

// turnLoadOf arranges the readings of the turns, the days oldest first.
func turnLoadOf(readings []turnReading) TurnLoad {
	out := TurnLoad{Days: []TurnDayLoad{}}
	var total turnReading
	var agents, services []sliceReading
	for _, r := range readings {
		if r.dim != "" {
			slice := sliceReading{key: r.key, name: r.name, byDay: !r.isTotal, day: r.day, count: r.turns}
			if r.dim == groupByAgent {
				agents = append(agents, slice)
			} else {
				services = append(services, slice)
			}
			continue
		}
		if r.isTotal {
			total = r
			continue
		}
		if r.day == "" {
			out.StartedOutside = r.turns
			continue
		}
		out.Days = append(out.Days, TurnDayLoad{Day: r.day, Turns: r.turns, Latency: latencyOf(r.turns, r.latency)})
	}
	slices.SortFunc(out.Days, func(a, b TurnDayLoad) int { return cmp.Compare(a.Day, b.Day) })
	out.Agents, out.Services = loadSlicesOf(agents), loadSlicesOf(services)
	none := noteNoTurnLatency
	if total.turns == 0 {
		none = noteNoTurnsInRange
	}
	out.Turns = total.turns
	out.Latency = coveredFigure(latencyOf(total.turns, total.latency), total.latency.measured, total.turns,
		none, "Latency is measured for turns:", nil, nil)
	return out
}

// CallDayLoad is the model calls of one UTC day.
type CallDayLoad struct {
	Day     string
	Calls   int
	Latency *Latency
	Tokens  *Tokens
}

// ModelLoad is the calls of one provider and model; both are nil when the calls do not name them.
type ModelLoad struct {
	Provider, Model *string
	Calls           int
	Latency         *Latency
	Tokens          *Tokens
	Days            []CallDayLoad
}

// CallLoad is the model calls of a range. StartedOutside is the calls no day shows: they start on a day outside the
// range. MoreModels is the models past the ones listed.
type CallLoad struct {
	Calls          Figure[int]
	StartedOutside int
	Latency        Figure[Latency]
	Tokens         Figure[Tokens]
	Days           []CallDayLoad
	Models         []ModelLoad
	MoreModels     int
	// Groups is the calls per agent or service; nil when the read was not asked to group them.
	Groups *LoadSlices
}

// modelKey identifies a provider and model, a missing name apart from an empty one.
type modelKey struct {
	provider, model     string
	noProvider, noModel bool
}

func modelKeyOf(provider, model *string) modelKey {
	return modelKey{provider: textOr(provider, ""), model: textOr(model, ""), noProvider: provider == nil, noModel: model == nil}
}

func callDayOf(r callReading) CallDayLoad {
	return CallDayLoad{Day: r.day, Calls: r.calls, Latency: latencyOf(r.calls, r.latency), Tokens: tokensOf(r.calls, r.tokens)}
}

// compareNames orders two names, a missing one last.
func compareNames(a, b *string) int {
	switch {
	case a == nil && b == nil:
		return 0
	case a == nil:
		return 1
	case b == nil:
		return -1
	}
	return collation.Compare(*a, *b)
}

func sortCallDays(days []CallDayLoad) {
	slices.SortFunc(days, func(a, b CallDayLoad) int { return cmp.Compare(a.Day, b.Day) })
}

// splitCallReadings splits the readings into the total, the days and the models with their days. The calls with no day
// are the ones that started outside the range.
func splitCallReadings(readings []callReading) (total callReading, startedOutside int, days []CallDayLoad, models []ModelLoad) {
	days, models = []CallDayLoad{}, []ModelLoad{}
	modelDays := map[modelKey][]CallDayLoad{}
	for _, r := range readings {
		switch {
		case r.byGroup:
		case r.byDay && r.day == "":
			if !r.byModel {
				startedOutside = r.calls
			}
		case r.byModel && r.byDay:
			key := modelKeyOf(r.provider, r.model)
			modelDays[key] = append(modelDays[key], callDayOf(r))
		case r.byModel:
			models = append(models, ModelLoad{
				Provider: r.provider, Model: r.model, Calls: r.calls,
				Latency: latencyOf(r.calls, r.latency), Tokens: tokensOf(r.calls, r.tokens),
			})
		case r.byDay:
			days = append(days, callDayOf(r))
		default:
			total = r
		}
	}
	for i := range models {
		models[i].Days = modelDays[modelKeyOf(models[i].Provider, models[i].Model)]
		sortCallDays(models[i].Days)
	}
	return total, startedOutside, days, models
}

// callSlicesOf is the calls per agent or service among the readings.
func callSlicesOf(readings []callReading) LoadSlices {
	var out []sliceReading
	for _, r := range readings {
		if r.byGroup {
			out = append(out, sliceReading{key: r.groupKey, name: r.groupName, byDay: r.byDay, day: r.day, count: r.calls, tokens: r.tokens})
		}
	}
	return loadSlicesOf(out)
}

// callLoadOf arranges the readings of the model calls: the days oldest first, the models with most calls first.
func callLoadOf(readings []callReading) CallLoad {
	total, startedOutside, days, models := splitCallReadings(readings)
	sortCallDays(days)
	slices.SortFunc(models, func(a, b ModelLoad) int {
		return cmp.Or(cmp.Compare(b.Calls, a.Calls), compareNames(a.Provider, b.Provider), compareNames(a.Model, b.Model))
	})
	out := CallLoad{StartedOutside: startedOutside, Days: days, Models: models[:min(len(models), maxLoadModels)]}
	out.MoreModels = len(models) - len(out.Models)
	docs := new(modelCallGuide)
	if total.calls == 0 {
		unlock := new(modelCallUnlock)
		out.Calls = unavailable[int](noteNoModelCalls, unlock, docs)
		out.Latency = unavailable[Latency](noteNoModelCalls, unlock, docs)
		out.Tokens = unavailable[Tokens](noteNoModelCalls, unlock, docs)
		return out
	}
	out.Calls = available(total.calls)
	out.Latency = coveredFigure(latencyOf(total.calls, total.latency), total.latency.measured, total.calls,
		noteNoCallLatency, "Latency is measured for model calls:", nil, nil)
	out.Tokens = coveredFigure(tokensOf(total.calls, total.tokens), total.tokens.measured, total.calls,
		noteNoCallTokens, "Token usage is reported by model calls:", new(usageUnlock), docs)
	return out
}
