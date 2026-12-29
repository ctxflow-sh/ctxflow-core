package analytics

import (
	"context"

	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/api/guard"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/ptrx"
	"github.com/ctxflow-sh/ctxflow-core/go/internal/platform/tenant"
)

type metricsInput struct {
	EnvironmentPath
	RangeQuery
	Agent string `query:"agent" minLength:"1" maxLength:"1024" doc:"Only this agent: an id from listEnvironmentAgents."`
}

type metricsOutput struct{ Body EnvironmentMetricsBody }

type loadInput struct {
	EnvironmentPath
	RangeQuery
}

type callInput struct {
	EnvironmentPath
	RangeQuery
	By string `query:"by" enum:"agent,service" doc:"Also list the calls per agent or per service."`
}

type loadOutput[B any] struct{ Body B }

// loadHandler answers a read of the load of an environment over the window of the request.
func loadHandler[T, B any](svc *Service, read func(context.Context, tenant.Context, string, Range) (T, error), body func(Range, T) B) func(context.Context, guard.Tenant, *loadInput) (*loadOutput[B], error) {
	return func(ctx context.Context, t guard.Tenant, in *loadInput) (*loadOutput[B], error) {
		if err := svc.orderedRange(&in.RangeQuery, nil); err != nil {
			return nil, err
		}
		out, err := read(ctx, ctxOf(t), in.EnvironmentID, in.window())
		return &loadOutput[B]{Body: body(in.window(), out)}, err
	}
}

// callHandler answers the read of the model calls, broken down as the request asks.
func callHandler(svc *Service) func(context.Context, guard.Tenant, *callInput) (*loadOutput[ModelCallMetricsBody], error) {
	return func(ctx context.Context, t guard.Tenant, in *callInput) (*loadOutput[ModelCallMetricsBody], error) {
		read := func(ctx context.Context, c tenant.Context, environmentID string, r Range) (CallLoad, error) {
			return svc.ModelCallMetrics(ctx, c, environmentID, r, in.By)
		}
		return loadHandler(svc, read, modelCallMetricsBody)(ctx, t, &loadInput{EnvironmentPath: in.EnvironmentPath, RangeQuery: in.RangeQuery})
	}
}

func registerMetrics(a *api.API, svc *Service) {
	registerRead(a, environmentsTag, "getEnvironmentMetrics", "metrics", "Metrics of an environment",
		"Each as numerator and denominator, filtered by `from` (inclusive), `to` (exclusive) and `agent`. "+
			"A metric whose signals are missing is `unavailable` with the reason. Without `from` and `to` the window is the last 24 hours.", true, func(ctx context.Context, t guard.Tenant, in *metricsInput) (*metricsOutput, error) {
			if err := svc.orderedRange(&in.RangeQuery, nil); err != nil {
				return nil, err
			}
			out, err := svc.EnvironmentMetrics(ctx, ctxOf(t), in.EnvironmentID, MetricsQuery{Range: in.window(), Agent: ptrx.NilIfZero(in.Agent)})
			return &metricsOutput{Body: environmentMetricsBody(out)}, err
		})
	registerRead(a, environmentsTag, "getTurnMetrics", "metrics/turns", "Turns of an environment",
		"The turns and their latency per UTC day of their start and over the whole range. The range selects by the time received, from "+
			"`from` (inclusive) to `to` (exclusive); a turn that started on a UTC day outside it counts in the total (`startedOutside`) and on no day. "+
			"The turns are the ones the health of the environment counts over the same range. They are also listed per agent and per "+
			"service, the ones with most turns first, at most 50 of each, with the rest summed apart. Without `from` and `to` the window is the last 24 hours.", false,
		loadHandler(svc, svc.TurnMetrics, turnMetricsBody))
	registerRead(a, environmentsTag, "getModelCallMetrics", "metrics/model-calls", "Model calls of an environment",
		"The model calls, their latency and their tokens per UTC day of their start, per provider and model and over the whole range. The range "+
			"selects by the time received, from `from` (inclusive) to `to` (exclusive); a call that started on a UTC day outside it counts in the total "+
			"(`startedOutside`) and in its model, on no day. A call that wraps another call that reports tokens is counted once: as its direct parent, or through plain spans when it was still open as the inner one started. "+
			"With `by` the calls and their tokens are also listed per agent (the one of the turn of the call) or per service (the one of the call span), "+
			"at most 50, with the rest summed apart. Without `from` and `to` the window is the last 24 hours.", false,
		callHandler(svc))
	registerRead(a, environmentsTag, "getToolCallMetrics", "metrics/tool-calls", "Tool calls of an environment",
		"The tool calls and their latency per UTC day of their start, per tool and over the whole range. The range selects by the time "+
			"received, from `from` (inclusive) to `to` (exclusive); a call that started on a UTC day outside it counts in the total "+
			"(`startedOutside`) and in its tool, on no day. The calls are the ones the failed tools of the health of the environment are counted "+
			"over: a client and server pair counts once, and a plain retrieval is no tool call. Without `from` and `to` the window is the last 24 hours.", false,
		loadHandler(svc, svc.ToolCallMetrics, toolCallMetricsBody))
	registerRead(a, environmentsTag, "getAppCallMetrics", "metrics/app-calls", "App calls of an environment",
		"The HTTP, database and MCP calls, inside and outside agent turns and pipeline steps, and their latency per UTC day of their start, "+
			"per protocol and over the whole range. The range selects by the time received, from `from` (inclusive) to `to` (exclusive); a call that "+
			"started on a UTC day outside it counts in the total (`startedOutside`) and in its protocol, on no day. Not counted: an incoming HTTP request, "+
			"the server side of an MCP client and server pair, the HTTP request that carries a model, tool or MCP call, MCP protocol messages and tool calls. Without `from` "+
			"and `to` the window is the last 24 hours.", false,
		loadHandler(svc, svc.AppCallMetrics, appCallMetricsBody))
	registerRead(a, environmentsTag, "getStaleContextMetrics", "metrics/stale-context", "Stale context of an environment",
		"The retrieved items with a stale source over the items with a known source state, over the whole range and per UTC day of the start "+
			"of the retrieval call. The total is the one of the metrics of the environment over the same range. The range selects by the "+
			"time received, from `from` (inclusive) to `to` (exclusive). Without `from` and `to` the window is the last 24 hours.", false,
		loadHandler(svc, svc.StaleContextMetrics, staleContextMetricsBody))
	registerRead(a, environmentsTag, "getContextMetrics", "metrics/context", "Context figures of an environment",
		"Missing retrieval, failed tool calls and failed retrieval calls, each over the whole range and per UTC day of the start of the "+
			"unit. The totals are the ones of the health of the environment over the same range. The range selects by the time received, from "+
			"`from` (inclusive) to `to` (exclusive). Without `from` and `to` the window is the last 24 hours.", false,
		loadHandler(svc, svc.ContextMetrics, contextMetricsBody))
	registerRead(a, environmentsTag, "getIngestMetrics", "metrics/ingest", "Spans received by an environment",
		"The spans received and their ingest lag (from the end of a span to its reception), per UTC day received and over the whole "+
			"range, from `from` (inclusive) to `to` (exclusive). Re-sent spans count. A span with no end time, or one that ends after it was "+
			"received, has no lag. The spans are the ones the health of the environment counts over the same range. `total.spans` is "+
			"unavailable only when the environment never received a span: a range without any gives 0. Without `from` and `to` "+
			"the window is the last 24 hours.", false,
		loadHandler(svc, svc.IngestMetrics, ingestMetricsBody))
	registerRead(a, environmentsTag, "getPipelineMetrics", "metrics/pipelines", "Pipeline runs of an environment",
		"The pipeline runs per UTC day of their start, the failed ones and the latency of each step of each pipeline. The range selects by the "+
			"time received, from `from` (inclusive) to `to` (exclusive). The runs and the failed runs are the ones the health of the environment "+
			"counts over the same range, and the steps are those of the same runs; a run that started outside the range is only counted in "+
			"`runs.startedOutside`. Without `from` and `to` the window is the last 24 hours.", false,
		loadHandler(svc, svc.PipelineMetrics, pipelineMetricsBody))
}
