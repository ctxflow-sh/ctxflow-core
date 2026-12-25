package analytics

import (
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/slicesx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/wire"
)

// The wire shape of the load reads: the turns and the model calls of a range.

// TurnTotalBody is the turns of the whole range.
type TurnTotalBody struct {
	Turns          int                 `json:"turns"`
	StartedOutside int                 `json:"startedOutside" doc:"Turns of the total that no day lists: they started on a UTC day that the range does not touch."`
	Latency        FigureBody[Latency] `json:"latency"`
}

// TurnDayBody is the turns of one UTC day.
type TurnDayBody struct {
	Day     string                `json:"day" format:"date"`
	Turns   int                   `json:"turns"`
	Latency api.Nullable[Latency] `json:"latency"`
}

// GroupTurnDayBody is the turns of a group on one UTC day.
type GroupTurnDayBody struct {
	Day   string `json:"day" format:"date"`
	Turns int    `json:"turns"`
}

// AgentTurnsBody is the turns of one agent.
type AgentTurnsBody struct {
	Agent api.Nullable[AgentRef] `json:"agent"`
	Turns int                    `json:"turns"`
	Days  []GroupTurnDayBody     `json:"days"`
}

// ServiceTurnsBody is the turns of one service.
type ServiceTurnsBody struct {
	Service *string            `json:"service" nullable:"true"`
	Turns   int                `json:"turns"`
	Days    []GroupTurnDayBody `json:"days"`
}

// OtherTurnsBody is the turns of the agents or services past the ones listed.
type OtherTurnsBody struct {
	Turns int                `json:"turns"`
	Days  []GroupTurnDayBody `json:"days"`
}

// TurnMetricsBody is the response of the turn metrics. A day with no turn is not listed.
type TurnMetricsBody struct {
	Window        AppliedWindow                `json:"window"`
	Total         TurnTotalBody                `json:"total"`
	Days          []TurnDayBody                `json:"days"`
	Agents        []AgentTurnsBody             `json:"agents" doc:"Most turns first, then name; at most 50. A turn with no agent span has a null agent."`
	OtherAgents   api.Nullable[OtherTurnsBody] `json:"otherAgents"`
	Services      []ServiceTurnsBody           `json:"services" doc:"Most turns first, then name; at most 50."`
	OtherServices api.Nullable[OtherTurnsBody] `json:"otherServices"`
}

// CallTotalBody is the model calls of the whole range.
type CallTotalBody struct {
	Calls          FigureBody[int]     `json:"calls"`
	StartedOutside int                 `json:"startedOutside" doc:"Calls of the total that no day lists: they started on a UTC day that the range does not touch."`
	Latency        FigureBody[Latency] `json:"latency"`
	Tokens         FigureBody[Tokens]  `json:"tokens"`
}

// CallDayBody is the model calls of one UTC day.
type CallDayBody struct {
	Day     string                `json:"day" format:"date"`
	Calls   int                   `json:"calls"`
	Latency api.Nullable[Latency] `json:"latency"`
	Tokens  api.Nullable[Tokens]  `json:"tokens"`
}

// ModelLoadBody is the model calls of one provider and model.
type ModelLoadBody struct {
	Provider *string               `json:"provider" nullable:"true"`
	Model    *string               `json:"model" nullable:"true"`
	Calls    int                   `json:"calls"`
	Latency  api.Nullable[Latency] `json:"latency"`
	Tokens   api.Nullable[Tokens]  `json:"tokens"`
	Days     []CallDayBody         `json:"days"`
}

// GroupCallDayBody is the model calls of a group on one UTC day.
type GroupCallDayBody struct {
	Day    string               `json:"day" format:"date"`
	Calls  int                  `json:"calls"`
	Tokens api.Nullable[Tokens] `json:"tokens"`
}

// CallGroupBody is the model calls of one agent or service: its id or name (key) and its display name.
type CallGroupBody struct {
	Key    *string              `json:"key" nullable:"true"`
	Name   *string              `json:"name" nullable:"true"`
	Calls  int                  `json:"calls"`
	Tokens api.Nullable[Tokens] `json:"tokens"`
	Days   []GroupCallDayBody   `json:"days"`
}

// OtherCallsBody is the model calls of the agents or services past the ones listed.
type OtherCallsBody struct {
	Calls  int                  `json:"calls"`
	Tokens api.Nullable[Tokens] `json:"tokens"`
	Days   []GroupCallDayBody   `json:"days"`
}

// ModelCallMetricsBody is the response of the model call metrics. A day with no call is not listed.
type ModelCallMetricsBody struct {
	Window     AppliedWindow   `json:"window"`
	Total      CallTotalBody   `json:"total"`
	Days       []CallDayBody   `json:"days"`
	Models     []ModelLoadBody `json:"models" doc:"Most calls first, then provider, then model; at most 50."`
	MoreModels int             `json:"moreModels" doc:"Models past the ones listed; the totals include them."`

	Groups      api.Nullable[[]CallGroupBody] `json:"groups" doc:"Null without by. Most calls first, then name; at most 50."`
	OtherGroups api.Nullable[OtherCallsBody]  `json:"otherGroups"`
}

func loadWindowBody(r Range) AppliedWindow {
	return AppliedWindow{From: wire.ISO(r.From), To: wire.ISO(r.To)}
}

func turnDayBody(d TurnDayLoad) TurnDayBody {
	return TurnDayBody{Day: d.Day, Turns: d.Turns, Latency: nullableOf(d.Latency)}
}

func groupTurnDayBody(d sliceDay) GroupTurnDayBody {
	return GroupTurnDayBody{Day: d.day, Turns: d.count}
}

func agentTurnsBody(g LoadSlice) AgentTurnsBody {
	var agent *AgentRef
	if g.Key != nil {
		agent = new(agentRefOf(*g.Key, g.Name))
	}
	return AgentTurnsBody{Agent: nullableOf(agent), Turns: g.count, Days: slicesx.Map(g.days, groupTurnDayBody)}
}

func serviceTurnsBody(g LoadSlice) ServiceTurnsBody {
	return ServiceTurnsBody{Service: g.Key, Turns: g.count, Days: slicesx.Map(g.days, groupTurnDayBody)}
}

func otherTurnsBody(g *LoadSlice) api.Nullable[OtherTurnsBody] {
	if g == nil {
		return nullableOf[OtherTurnsBody](nil)
	}
	return api.Some(OtherTurnsBody{Turns: g.count, Days: slicesx.Map(g.days, groupTurnDayBody)})
}

func turnMetricsBody(r Range, t TurnLoad) TurnMetricsBody {
	return TurnMetricsBody{
		Window: loadWindowBody(r), Total: TurnTotalBody{Turns: t.Turns, StartedOutside: t.StartedOutside, Latency: figureBody(t.Latency)},
		Days:   slicesx.Map(t.Days, turnDayBody),
		Agents: slicesx.Map(t.Agents.Top, agentTurnsBody), OtherAgents: otherTurnsBody(t.Agents.Other),
		Services: slicesx.Map(t.Services.Top, serviceTurnsBody), OtherServices: otherTurnsBody(t.Services.Other),
	}
}

func callDayBody(d CallDayLoad) CallDayBody {
	return CallDayBody{Day: d.Day, Calls: d.Calls, Latency: nullableOf(d.Latency), Tokens: nullableOf(d.Tokens)}
}

func modelLoadBody(m ModelLoad) ModelLoadBody {
	return ModelLoadBody{
		Provider: m.Provider, Model: m.Model, Calls: m.Calls, Latency: nullableOf(m.Latency), Tokens: nullableOf(m.Tokens),
		Days: slicesx.Map(m.Days, callDayBody),
	}
}

func groupCallDayBody(d sliceDay) GroupCallDayBody {
	return GroupCallDayBody{Day: d.day, Calls: d.count, Tokens: nullableOf(tokensOf(d.count, d.tokens))}
}

func callGroupBody(g LoadSlice) CallGroupBody {
	return CallGroupBody{
		Key: g.Key, Name: g.Name, Calls: g.count, Tokens: nullableOf(tokensOf(g.count, g.tokens)),
		Days: slicesx.Map(g.days, groupCallDayBody),
	}
}

// callGroupsBody sets the groups of a read that was asked for them.
func callGroupsBody(out *ModelCallMetricsBody, groups *LoadSlices) {
	if groups == nil {
		return
	}
	out.Groups = api.Some(slicesx.Map(groups.Top, callGroupBody))
	if g := groups.Other; g != nil {
		out.OtherGroups = api.Some(OtherCallsBody{
			Calls: g.count, Tokens: nullableOf(tokensOf(g.count, g.tokens)), Days: slicesx.Map(g.days, groupCallDayBody),
		})
	}
}

func modelCallMetricsBody(r Range, c CallLoad) ModelCallMetricsBody {
	out := ModelCallMetricsBody{
		Window: loadWindowBody(r),
		Total: CallTotalBody{
			Calls: figureBody(c.Calls), StartedOutside: c.StartedOutside, Latency: figureBody(c.Latency), Tokens: figureBody(c.Tokens),
		},
		Days: slicesx.Map(c.Days, callDayBody), Models: slicesx.Map(c.Models, modelLoadBody), MoreModels: c.MoreModels,
	}
	callGroupsBody(&out, c.Groups)
	return out
}

// LoadTotalBody is the calls of the whole range.
type LoadTotalBody struct {
	Calls          FigureBody[int]     `json:"calls"`
	StartedOutside int                 `json:"startedOutside" doc:"Calls of the total that no day lists: they started on a UTC day that the range does not touch."`
	Latency        FigureBody[Latency] `json:"latency"`
}

// LoadDayBody is the calls of one UTC day.
type LoadDayBody struct {
	Day     string                `json:"day" format:"date"`
	Calls   int                   `json:"calls"`
	Latency api.Nullable[Latency] `json:"latency"`
}

// ToolLoadBody is the calls of one tool.
type ToolLoadBody struct {
	Tool    string                `json:"tool"`
	Calls   int                   `json:"calls"`
	Latency api.Nullable[Latency] `json:"latency"`
}

// ToolCallMetricsBody is the response of the tool call metrics. A day with no call is not listed.
type ToolCallMetricsBody struct {
	Window    AppliedWindow  `json:"window"`
	Total     LoadTotalBody  `json:"total"`
	Days      []LoadDayBody  `json:"days"`
	Tools     []ToolLoadBody `json:"tools" doc:"Most calls first, then name; at most 50."`
	MoreTools int            `json:"moreTools" doc:"Tools past the ones listed; the totals include them."`
}

// ProtocolLoadBody is the app calls of one protocol.
type ProtocolLoadBody struct {
	Protocol string                `json:"protocol" enum:"http,db,mcp"`
	Calls    int                   `json:"calls"`
	Latency  api.Nullable[Latency] `json:"latency"`
}

// AppCallMetricsBody is the response of the app call metrics. A day with no call is not listed.
type AppCallMetricsBody struct {
	Window    AppliedWindow      `json:"window"`
	Total     LoadTotalBody      `json:"total"`
	Days      []LoadDayBody      `json:"days"`
	Protocols []ProtocolLoadBody `json:"protocols" doc:"Most calls first, then protocol; only protocols with calls."`
}

// RatioDayBody is the numerator and the denominator of one UTC day.
type RatioDayBody struct {
	Day         string `json:"day" format:"date"`
	Numerator   int    `json:"numerator"`
	Denominator int    `json:"denominator"`
}

// ContextFigureBody is a ratio over the whole range and per day.
type ContextFigureBody struct {
	Total          FigureBody[Ratio] `json:"total"`
	StartedOutside int               `json:"startedOutside" doc:"Units of the denominator that no day lists: they started on a UTC day that the range does not touch."`
	Days           []RatioDayBody    `json:"days" doc:"A day with a denominator of 0 is not listed."`
}

// StaleContextFigureBody is the stale context over the whole range and per day.
type StaleContextFigureBody struct {
	Total          FigureBody[Ratio] `json:"total"`
	StartedOutside int               `json:"startedOutside" doc:"Items of the denominator that no day lists: their retrieval call started on a UTC day that the range does not touch."`
	Days           []RatioDayBody    `json:"days" doc:"A day with a denominator of 0 is not listed."`
	EvaluatedFrom  *string           `json:"evaluatedFrom" nullable:"true" format:"date" doc:"The first day that is evaluated in full when the range holds more retrieved items than are evaluated; no earlier day is listed. It can be the day after the range, and then no day is listed. Null when all are evaluated, or when only items whose retrieval call has no start were left out."`
}

// StaleContextMetricsBody is the response of the stale context metrics.
type StaleContextMetricsBody struct {
	Window AppliedWindow          `json:"window"`
	Stale  StaleContextFigureBody `json:"stale"`
}

// ContextMetricsBody is the response of the context metrics.
type ContextMetricsBody struct {
	Window           AppliedWindow     `json:"window"`
	MissingRetrieval ContextFigureBody `json:"missingRetrieval"`
	FailedTools      ContextFigureBody `json:"failedTools"`
	FailedRetrievals ContextFigureBody `json:"failedRetrievals"`
}

func loadTotalBody(t LoadTotals) LoadTotalBody {
	return LoadTotalBody{Calls: figureBody(t.Calls), StartedOutside: t.StartedOutside, Latency: figureBody(t.Latency)}
}

func loadDayBody(d LoadDay) LoadDayBody {
	return LoadDayBody{Day: d.Day, Calls: d.Calls, Latency: nullableOf(d.Latency)}
}

func toolLoadBody(g LoadGroup) ToolLoadBody {
	return ToolLoadBody{Tool: g.Name, Calls: g.Calls, Latency: nullableOf(g.Latency)}
}

func protocolLoadBody(g LoadGroup) ProtocolLoadBody {
	return ProtocolLoadBody{Protocol: g.Name, Calls: g.Calls, Latency: nullableOf(g.Latency)}
}

func toolCallMetricsBody(r Range, t ToolCallLoad) ToolCallMetricsBody {
	return ToolCallMetricsBody{
		Window: loadWindowBody(r), Total: loadTotalBody(t.LoadTotals), Days: slicesx.Map(t.Days, loadDayBody),
		Tools: slicesx.Map(t.Tools, toolLoadBody), MoreTools: t.MoreTools,
	}
}

func appCallMetricsBody(r Range, a AppCallLoad) AppCallMetricsBody {
	return AppCallMetricsBody{
		Window: loadWindowBody(r), Total: loadTotalBody(a.LoadTotals), Days: slicesx.Map(a.Days, loadDayBody),
		Protocols: slicesx.Map(a.Protocols, protocolLoadBody),
	}
}

func ratioDayBody(d RatioDay) RatioDayBody { return RatioDayBody(d) }

func contextFigureBody(f ContextFigure) ContextFigureBody {
	return ContextFigureBody{Total: figureBody(f.Total), StartedOutside: f.StartedOutside, Days: slicesx.Map(f.Days, ratioDayBody)}
}

func staleContextMetricsBody(r Range, s StaleContextFigure) StaleContextMetricsBody {
	stale := contextFigureBody(s.ContextFigure)
	return StaleContextMetricsBody{
		Window: loadWindowBody(r),
		Stale: StaleContextFigureBody{
			Total: stale.Total, StartedOutside: stale.StartedOutside, Days: stale.Days, EvaluatedFrom: s.EvaluatedFrom,
		},
	}
}

func contextMetricsBody(r Range, c ContextLoad) ContextMetricsBody {
	return ContextMetricsBody{
		Window:           loadWindowBody(r),
		MissingRetrieval: contextFigureBody(c.MissingRetrieval), FailedTools: contextFigureBody(c.FailedTools),
		FailedRetrievals: contextFigureBody(c.FailedRetrievals),
	}
}
