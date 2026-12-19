//go:build integration

package integration

import (
	"fmt"
	"testing"
)

// StepRow is a step span (latest version of each span), as the span row and its children hold it.
type StepRow struct {
	TraceRef          string  `db:"trace_ref"`
	SpanRef           string  `db:"span_ref"`
	Name              string  `db:"name"`
	Status            string  `db:"status"`
	Attempt           *int32  `db:"attempt"`
	ParentSpanRef     *string `db:"parent_span_ref"`
	PipelineRef       *string `db:"pipeline_ref"`
	PipelineName      *string `db:"pipeline_name"`
	ParentPipelineRef *string `db:"parent_pipeline_ref"`
	// Truncated and Ignored are what the step keeps besides its lists: truncated, and the keys the ingest left out.
	Truncated *bool    `db:"truncated"`
	Ignored   []string `db:"ignored"`
}

// StepsOf returns the steps of an environment, by trace and start.
func StepsOf(t testing.TB, tenant Tenant) []StepRow {
	t.Helper()
	return Rows[StepRow](t, `
		select trace_ref, span_ref, name, status, attempt, parent_span_ref, pipeline_ref, pipeline_name,
			parent_pipeline_ref, truncated, ignored
		from (
			select distinct on (s.trace_id, s.span_id)
				s.trace_id as trace_ref, s.span_id as span_ref, coalesce(s.step_name, s.name) as name, s.step_status as status,
				s.step_attempt as attempt, nullif(s.parent_span_id, '') as parent_span_ref,
				s.pipeline_ref, s.pipeline_name, s.pipeline_parent_ref as parent_pipeline_ref,
				s.step_truncated as truncated, s.step_ignored as ignored, s.started_at
			from span s
			where s.tenant_id = $1 and s.project_id = $2 and s.environment_id = $3 and s.step_kind is not null
			order by s.trace_id, s.span_id, s.seq desc) x
		order by trace_ref, started_at, span_ref`, tenant.TenantID, tenant.ProjectID, tenant.EnvironmentID)
}

// EdgeRow is one artifact a step names (input or output), or a pair of an explicit derivation (both set).
type EdgeRow struct {
	Step     *string
	Attempt  *int32
	Status   string
	TraceRef string
	Input    *string
	Output   *string
}

type edgeQueryRow struct {
	Step     *string `db:"step"`
	Attempt  *int32  `db:"attempt"`
	Status   string  `db:"status"`
	TraceRef string  `db:"trace_ref"`
	IK       *string `db:"ik"`
	IR       *string `db:"ir"`
	IV       *string `db:"iv"`
	OK       *string `db:"ok"`
	OR       *string `db:"or_"`
	OV       *string `db:"ov"`
}

// edgeLabel is the label of an artifact version: kind:ref@version_key; a plain value has no kind and an unknown
// version shows no @.
func edgeLabel(kind, ref, version string) *string {
	if kind == "" {
		kind = "plain"
	}
	s := kind + ":" + ref
	if version != "" {
		s += "@" + version
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// EdgesOf returns what the steps of an environment name, one row per input, per output and per derivation pair: the
// lists of span_artifact_ref and span_artifact_pair of the latest version of each step span. A version is its label,
// else its hash, else unknown ("").
func EdgesOf(t testing.TB, tenant Tenant) []EdgeRow {
	t.Helper()
	rows := Rows[edgeQueryRow](t, `
		with latest as (
			select distinct on (s.trace_id, s.span_id) s.id, s.trace_id, s.span_id, s.name, s.step_name, s.step_attempt, s.step_status
			from span s
			where s.tenant_id = $1 and s.project_id = $2 and s.environment_id = $3 and s.step_kind is not null
			order by s.trace_id, s.span_id, s.seq desc),
		ver as (
			select r.span_id, r.direction, r.position, r.artifact_kind as kind, r.artifact_ref as ref,
				case when r.version_label is not null then 'v:' || r.version_label
					when r.version_hash is not null then 'h:' || r.version_hash else '' end as version
			from span_artifact_ref r
			where r.tenant_id = $1 and r.project_id = $2 and r.environment_id = $3 and r.direction in ('input', 'output'))
		select step, attempt, status, trace_ref, ik, ir, iv, ok, or_, ov from (
			select coalesce(l.step_name, l.name) as step, l.step_attempt as attempt, l.step_status as status, l.trace_id as trace_ref,
				i.kind as ik, i.ref as ir, i.version as iv, null::text as ok, null::text as or_, null::text as ov
			from latest l join ver i on i.span_id = l.id and i.direction = 'input'
			union all
			select coalesce(l.step_name, l.name), l.step_attempt, l.step_status, l.trace_id, null, null, null, o.kind, o.ref, o.version
			from latest l join ver o on o.span_id = l.id and o.direction = 'output'
			union all
			select coalesce(l.step_name, l.name), l.step_attempt, l.step_status, l.trace_id, i.kind, i.ref, i.version, o.kind, o.ref, o.version
			from latest l
			join span_artifact_pair p on p.span_id = l.id
			join ver i on i.span_id = l.id and i.direction = 'input' and i.position = p.input_position
			join ver o on o.span_id = l.id and o.direction = 'output' and o.position = p.output_position) e
		order by step, ir nulls first, or_ nulls first, ok nulls first, ik nulls first`,
		tenant.TenantID, tenant.ProjectID, tenant.EnvironmentID)
	edges := make([]EdgeRow, len(rows))
	for i, r := range rows {
		edges[i] = EdgeRow{Step: r.Step, Attempt: r.Attempt, Status: r.Status, TraceRef: r.TraceRef}
		if r.IR != nil {
			edges[i].Input = edgeLabel(deref(r.IK), *r.IR, deref(r.IV))
		}
		if r.OR != nil {
			edges[i].Output = edgeLabel(deref(r.OK), *r.OR, deref(r.OV))
		}
	}
	return edges
}

// StepShape counts the edges of one step: inputs only, outputs only, and pairs.
type StepShape struct{ Inputs, Outputs, Pairs int }

// ShapeOf counts the edges of one step as inputs, outputs and pairs.
func ShapeOf(edges []EdgeRow, step string) StepShape {
	var s StepShape
	for _, e := range edges {
		if e.Step == nil || *e.Step != step {
			continue
		}
		switch {
		case e.Input != nil && e.Output == nil:
			s.Inputs++
		case e.Input == nil && e.Output != nil:
			s.Outputs++
		case e.Input != nil && e.Output != nil:
			s.Pairs++
		}
	}
	return s
}

func (e EdgeRow) String() string {
	return fmt.Sprintf("%s: %s -> %s", deref(e.Step), deref(e.Input), deref(e.Output))
}
