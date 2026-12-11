import type postgres from "postgres";
import type { Tenant } from "./seed.ts";

/** A step span (latest version of each span), as the `span` row and its children hold it. */
export interface StepRow {
  trace_ref: string;
  span_ref: string;
  name: string;
  status: string;
  attempt: number | null;
  parent_span_ref: string | null;
  pipeline_ref: string | null;
  pipeline_name: string | null;
  parent_pipeline_ref: string | null;
  /** What the step keeps besides its lists: `truncated` and the keys the ingest left out. */
  declared: { truncated?: true; ignored?: string[] };
}

/** The steps of an environment, by trace and start. */
export async function stepsOf(
  admin: postgres.Sql,
  tenant: Tenant,
): Promise<StepRow[]> {
  const rows = await admin<
    (Omit<StepRow, "declared"> & {
      truncated: boolean | null;
      ignored: string[] | null;
    })[]
  >`
    select * from (
      select distinct on (s.trace_id, s.span_id)
        s.trace_id as trace_ref, s.span_id as span_ref, coalesce(s.step_name, s.name) as name, s.step_status as status,
        s.step_attempt as attempt, nullif(s.parent_span_id, '') as parent_span_ref,
        s.pipeline_ref, s.pipeline_name, s.pipeline_parent_ref as parent_pipeline_ref,
        s.step_truncated as truncated, s.step_ignored as ignored, s.started_at
      from span s
      where s.tenant_id = ${tenant.tenantId} and s.project_id = ${tenant.projectId}
        and s.environment_id = ${tenant.environmentId} and s.step_kind is not null and s.step_kind <> 'pipeline'
      order by s.trace_id, s.span_id, s.seq desc) x
    order by trace_ref, started_at, span_ref`;
  return rows.map(({ truncated, ignored, ...step }) => ({
    ...step,
    declared: {
      ...(truncated === true ? { truncated: true as const } : {}),
      ...(ignored !== null && ignored.length > 0 ? { ignored } : {}),
    },
  }));
}

/** Label of an artifact version: `kind:ref@version_key`; a plain value has no kind and an unknown version shows no `@`. */
const label = (kind: string, ref: string, versionKey: string) =>
  `${kind === "" ? "plain" : kind}:${ref}${versionKey === "" ? "" : `@${versionKey}`}`;

/** One artifact a step names (`input` or `output`), or a pair of an explicit derivation (both set). */
export interface EdgeRow {
  step: string | null;
  attempt: number | null;
  status: string;
  trace_ref: string;
  input: string | null;
  output: string | null;
}

/**
 * What the steps of an environment name, one row per input, per output and per derivation pair:
 * the lists of `span_artifact_ref` and `span_artifact_pair` of the latest version of each step span.
 * A version is its label, else its hash, else unknown (`''`).
 */
export async function edgesOf(
  admin: postgres.Sql,
  tenant: Tenant,
): Promise<EdgeRow[]> {
  const rows = await admin<
    {
      step: string | null;
      attempt: number | null;
      status: string;
      trace_ref: string;
      ik: string | null;
      ir: string | null;
      iv: string | null;
      ok: string | null;
      or_: string | null;
      ov: string | null;
    }[]
  >`
    with latest as (
      select distinct on (s.trace_id, s.span_id) s.id, s.trace_id, s.span_id, s.name, s.step_name, s.step_attempt, s.step_status
      from span s
      where s.tenant_id = ${tenant.tenantId} and s.project_id = ${tenant.projectId}
        and s.environment_id = ${tenant.environmentId} and s.step_kind is not null
      order by s.trace_id, s.span_id, s.seq desc),
    ver as (
      select r.span_id, r.direction, r.position, r.artifact_kind as kind, r.artifact_ref as ref,
        case when r.version_label is not null then 'v:' || r.version_label
             when r.version_hash is not null then 'h:' || r.version_hash else '' end as version
      from span_artifact_ref r
      where r.tenant_id = ${tenant.tenantId} and r.project_id = ${tenant.projectId}
        and r.environment_id = ${tenant.environmentId} and r.direction in ('input', 'output'))
    select * from (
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
    order by step, ir nulls first, or_ nulls first, ok nulls first, ik nulls first`;
  return rows.map((r) => ({
    step: r.step,
    attempt: r.attempt,
    status: r.status,
    trace_ref: r.trace_ref,
    input: r.ir === null ? null : label(r.ik ?? "", r.ir, r.iv ?? ""),
    output: r.or_ === null ? null : label(r.ok ?? "", r.or_, r.ov ?? ""),
  }));
}

/** The edges of one step as `{in, out, pair}` counts. */
export function shapeOf(edges: EdgeRow[], step: string) {
  const mine = edges.filter((e) => e.step === step);
  return {
    inputs: mine.filter((e) => e.input !== null && e.output === null).length,
    outputs: mine.filter((e) => e.input === null && e.output !== null).length,
    pairs: mine.filter((e) => e.input !== null && e.output !== null).length,
  };
}
