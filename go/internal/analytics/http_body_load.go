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

// TurnMetricsBody is the response of the turn metrics. A day with no turn is not listed.
type TurnMetricsBody struct {
	Window AppliedWindow `json:"window"`
	Total  TurnTotalBody `json:"total"`
	Days   []TurnDayBody `json:"days"`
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

// ModelCallMetricsBody is the response of the model call metrics. A day with no call is not listed.
type ModelCallMetricsBody struct {
	Window     AppliedWindow   `json:"window"`
	Total      CallTotalBody   `json:"total"`
	Days       []CallDayBody   `json:"days"`
	Models     []ModelLoadBody `json:"models" doc:"Most calls first, then provider, then model; at most 50."`
	MoreModels int             `json:"moreModels" doc:"Models past the ones listed; the totals include them."`
}

func loadWindowBody(r Range) AppliedWindow {
	return AppliedWindow{From: wire.ISO(r.From), To: wire.ISO(r.To)}
}

func turnDayBody(d TurnDayLoad) TurnDayBody {
	return TurnDayBody{Day: d.Day, Turns: d.Turns, Latency: nullableOf(d.Latency)}
}

func turnMetricsBody(r Range, t TurnLoad) TurnMetricsBody {
	return TurnMetricsBody{
		Window: loadWindowBody(r), Total: TurnTotalBody{Turns: t.Turns, StartedOutside: t.StartedOutside, Latency: figureBody(t.Latency)},
		Days: slicesx.Map(t.Days, turnDayBody),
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

func modelCallMetricsBody(r Range, c CallLoad) ModelCallMetricsBody {
	return ModelCallMetricsBody{
		Window: loadWindowBody(r),
		Total: CallTotalBody{
			Calls: figureBody(c.Calls), StartedOutside: c.StartedOutside, Latency: figureBody(c.Latency), Tokens: figureBody(c.Tokens),
		},
		Days: slicesx.Map(c.Days, callDayBody), Models: slicesx.Map(c.Models, modelLoadBody), MoreModels: c.MoreModels,
	}
}
