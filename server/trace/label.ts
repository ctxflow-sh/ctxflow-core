import type { span } from "../db/schema";

/** The columns of the latest version of a span that the per-trace rules read. */
export type LabelSpan = Pick<
  typeof span.$inferSelect,
  | "spanId"
  | "parentSpanId"
  | "startedAt"
  | "endedAt"
  | "status"
  | "conversationKey"
  | "endUserRef"
  | "pipelineRef"
  | "stepName"
  | "stepKind"
  | "turnKind"
  | "toolName"
  | "toolKind"
  | "agentName"
  | "llmOperation"
  | "llmModel"
  | "llmTokensIn"
  | "llmTokensOut"
>;

/** The rule that decided a label: 0 own value, 1 one mark in the trace, 2 time containment, 3 none. */
export type LabelRule = 0 | 1 | 2 | 3;

/** A label and the rule that decided it. `value` is null only under rule 3. */
export interface Labeled {
  value: string | null;
  rule: LabelRule;
}

/** The four labels of one span. `step` and `turn` hold span ids. */
export interface SpanLabel {
  spanId: string;
  conversation: Labeled;
  run: Labeled;
  step: Labeled;
  turn: Labeled;
}

/** One turn of a trace. */
export interface TraceTurn {
  /** The turn span, or for a trace-with-activity turn its earliest parentless span. */
  turnSpanId: string;
  /** True when the trace has no agent turn span and is itself the turn. */
  traceTurn: boolean;
  startedAt: string | null;
  endedAt: string | null;
  status: string;
  conversation: Labeled;
  endUser: string | null;
  agent: string | null;
  step: Labeled;
  tokensIn: number | null;
  tokensOut: number | null;
  model: string | null;
  /** The counted LLM spans of this turn (see `countedLlmIds`). */
  countedLlmSpanIds: string[];
}

export interface TraceLabels {
  spans: Map<string, SpanLabel>;
  turns: TraceTurn[];
  /** Every counted LLM span of the trace. */
  countedLlmSpanIds: string[];
}

interface Mark {
  id: string;
  value: string;
  start: number | null;
  end: number | null;
}

const TIME =
  /^(\d{4})-(\d\d)-(\d\d)[ T](\d\d):(\d\d):(\d\d)(?:\.(\d+))?(?:Z|([+-])(\d\d)(?::?(\d\d))?)?$/;

/** Days from 1970-01-01 to a proleptic Gregorian date (month 1-12). */
function daysFromCivil(y: number, m: number, d: number): number {
  const yy = m <= 2 ? y - 1 : y;
  const era = Math.floor(yy / 400);
  const yoe = yy - era * 400;
  const doy = Math.floor((153 * (m + (m > 2 ? -3 : 9)) + 2) / 5) + d - 1;
  const doe = yoe * 365 + Math.floor(yoe / 4) - Math.floor(yoe / 100) + doy;
  return era * 146097 + doe - 719468;
}

/**
 * Microseconds since the epoch of a timestamp text, or null when absent or unparsable (a null
 * time contains nothing and is contained by nothing). It reads the text Postgres returns under
 * DateStyle=ISO (`2026-12-08 10:00:00.123456+00`) and ISO 8601 (`T`, `Z`); any other DateStyle
 * output is unparsable and so treated as null. Parsed by arithmetic: a `Date.parse` per span
 * dominated the cost of a page of traces.
 */
function micros(value: string | null): number | null {
  if (value === null) return null;
  const m = TIME.exec(value);
  if (!m) return null;
  const y = +m[1]!;
  const mo = +m[2]!;
  const d = +m[3]!;
  const h = +m[4]!;
  const mi = +m[5]!;
  const sec = +m[6]!;
  const zh = +(m[9] ?? 0);
  const zm = +(m[10] ?? 0);
  const fraction = Number((m[7] ?? "").padEnd(6, "0").slice(0, 6));
  if (
    mo < 1 ||
    mo > 12 ||
    d < 1 ||
    d > 31 ||
    h > 24 ||
    (h === 24 && (mi > 0 || sec > 0)) ||
    mi > 59 ||
    sec > 59 ||
    zh > 23 ||
    zm > 59
  )
    return null;
  const zone = (m[8] === "-" ? -1 : 1) * (zh * 60 + zm);
  const seconds =
    daysFromCivil(y, mo, d) * 86400 + h * 3600 + (mi - zone) * 60 + sec;
  return seconds * 1e6 + fraction;
}

/**
 * A pipeline step span: `step_name` set and the kind a user step. The ingest adapters also fill
 * `step_name` (with the span name) on `ingest.*` and `data.write` spans, with `step_kind` `parse`,
 * `chunk`, `embed`, `upsert`, `delete`, `run`, `document` or `data-write`: those are lineage
 * records inside a step, never a step of their own. A user step is `generic` (`ctxflow.step.name`).
 */
const isStep = (s: LabelSpan) =>
  s.stepName !== null && (s.stepKind === null || s.stepKind === "generic");
const isAgent = (s: LabelSpan) => s.turnKind === "agent";
const isTool = (s: LabelSpan) => s.toolName !== null || s.toolKind !== null;
const isLlm = (s: LabelSpan) => s.llmOperation !== null;
const reportsTokens = (s: LabelSpan) =>
  s.llmTokensIn !== null || s.llmTokensOut !== null;

/**
 * The innermost mark that contains `s`, or null. Innermost: the latest start, then the earliest
 * end, then the lowest id. The containers must nest: the innermost has the smallest end of all of
 * them, otherwise two containers overlap and the answer is null (rule 3).
 */
function innermost(
  s: { id: string; start: number | null; end: number | null },
  marks: Mark[],
): Mark | null {
  if (s.start === null || s.end === null) return null;
  let best: Mark | null = null;
  let minEnd = Infinity;
  for (const m of marks) {
    if (m.id === s.id || m.start === null || m.end === null) continue;
    if (m.start > s.start || m.end < s.end) continue;
    if (m.end < minEnd) minEnd = m.end;
    if (
      best === null ||
      m.start > best.start! ||
      (m.start === best.start &&
        (m.end < best.end! || (m.end === best.end && m.id < best.id)))
    )
      best = m;
  }
  if (best === null) return null;
  return best.end === minEnd ? best : null;
}

interface MarkSet {
  marks: Mark[];
  byId: Map<string, Mark>;
  /** All marks hold one distinct value (rule 1). */
  single: boolean;
}

function markSet(marks: Mark[]): MarkSet {
  return {
    marks,
    byId: new Map(marks.map((m) => [m.id, m])),
    single: new Set(marks.map((m) => m.value)).size === 1,
  };
}

interface Resolved {
  mark: Mark | null;
  rule: LabelRule;
}

/**
 * Rules 0-3 of one dimension for span `s` over its marks. A value dimension has one mark per
 * carrier (`value` is the conversation or run value); a span dimension has one mark per marking
 * span (`value` is the span id). Rule 0: `s` is a mark. Rule 1: all marks hold one distinct value.
 * Rule 2: the innermost nesting container. Rule 3: none.
 */
function resolve(
  s: { id: string; start: number | null; end: number | null },
  set: MarkSet,
): Resolved {
  const own = set.byId.get(s.id);
  if (own) return { mark: own, rule: 0 };
  if (set.marks.length === 0) return { mark: null, rule: 3 };
  if (set.single) return { mark: set.marks[0]!, rule: 1 };
  const mark = innermost(s, set.marks);
  return mark ? { mark, rule: 2 } : { mark: null, rule: 3 };
}

const labeled = (r: Resolved): Labeled => ({
  value: r.mark?.value ?? null,
  rule: r.rule,
});

/** The start and end of each span in microseconds, parsed once per span. */
type Times = Map<string, { start: number | null; end: number | null }>;

/** Comparator: start (nulls last), then id. The order of every "first" in the rules. */
function byStartOf(times: Times) {
  return (a: LabelSpan, b: LabelSpan): number => {
    const x = times.get(a.spanId)!.start;
    const y = times.get(b.spanId)!.start;
    if (x !== y) {
      if (x === null) return 1;
      if (y === null) return -1;
      return x - y;
    }
    return a.spanId < b.spanId ? -1 : a.spanId > b.spanId ? 1 : 0;
  };
}

/**
 * Turn spans: an agent span whose direct parent is not an agent or a tool span (P3, one hop).
 * A trace with no turn span but with activity is one turn on its earliest parentless span.
 */
function turnMarks(
  spans: LabelSpan[],
  byId: Map<string, LabelSpan>,
  byStart: (a: LabelSpan, b: LabelSpan) => number,
): { marks: LabelSpan[]; traceTurn: boolean } {
  const agents = spans.filter(
    (s) =>
      isAgent(s) &&
      !((p) => p !== undefined && (isAgent(p) || isTool(p)))(
        s.parentSpanId === null ? undefined : byId.get(s.parentSpanId),
      ),
  );
  if (agents.length > 0) return { marks: agents, traceTurn: false };
  if (!spans.some((s) => isAgent(s) || isLlm(s) || isTool(s))) {
    return { marks: [], traceTurn: false };
  }
  const sorted = [...spans].sort(byStart);
  const root =
    sorted.find((s) => s.parentSpanId === null || !byId.has(s.parentSpanId)) ??
    sorted[0]!;
  return { marks: [root], traceTurn: true };
}

/**
 * Labels one trace. `spans` are the latest versions of the spans of ONE trace. Pure: no I/O, no
 * clock, no other state.
 *
 * Value dimensions (conversation, run) use rules 0-3 over the carriers (spans whose column is
 * not null). Span dimensions (step, turn) use the same rules over the marking spans: a step span
 * is `isStep`; a turn span is an agent span whose direct parent is not an agent or a tool
 * (P3), or, in a trace with activity and no such span, the trace itself (fallback turn).
 * P1: with more than one step span, the conversation and turn rules run inside each step (the
 * spans in no step form one more segment); the run rules always run over the whole trace.
 * Tokens of a turn: the counted LLM spans of the turn, or the turn span's own usage when none
 * of them reports tokens; the model is the first counted LLM span's.
 */
export function labelTrace(spans: LabelSpan[]): TraceLabels {
  const byId = new Map(spans.map((s) => [s.spanId, s]));
  const times: Times = new Map(
    spans.map((s) => [
      s.spanId,
      { start: micros(s.startedAt), end: micros(s.endedAt) },
    ]),
  );
  const byStart = byStartOf(times);
  const node = (s: LabelSpan) => ({ id: s.spanId, ...times.get(s.spanId)! });
  const markOf = (s: LabelSpan, value: string): Mark => ({
    ...node(s),
    value,
  });
  const ordered = [...spans].sort(byStart);

  // Step (span dimension, rules 0-3 over the whole trace).
  const stepMarks = ordered.filter(isStep).map((s) => markOf(s, s.spanId));
  const stepSet = markSet(stepMarks);
  const step = new Map(spans.map((s) => [s.spanId, resolve(node(s), stepSet)]));

  // Run (value dimension, whole trace).
  const runMarks = ordered
    .filter((s) => s.pipelineRef !== null)
    .map((s) => markOf(s, s.pipelineRef!));
  const runSet = markSet(runMarks);
  const run = new Map(spans.map((s) => [s.spanId, resolve(node(s), runSet)]));

  // Conversation and turn, per segment under P1.
  const { marks: turnSpans, traceTurn } = turnMarks(spans, byId, byStart);
  const convAll = ordered
    .filter((s) => s.conversationKey !== null)
    .map((s) => markOf(s, s.conversationKey!));
  const turnAll = turnSpans.map((s) => markOf(s, s.spanId));
  const segmentOf = (s: LabelSpan) =>
    stepMarks.length > 1 ? (step.get(s.spanId)!.mark?.id ?? null) : null;
  const segments = new Map<string | null, LabelSpan[]>();
  for (const s of ordered) {
    const key = segmentOf(s);
    const members = segments.get(key);
    if (members) members.push(s);
    else segments.set(key, [s]);
  }
  const conversation = new Map<string, Resolved>();
  const turn = new Map<string, Resolved>();
  for (const members of segments.values()) {
    const ids = new Set(members.map((s) => s.spanId));
    const conv = markSet(convAll.filter((m) => ids.has(m.id)));
    // A trace turn covers the whole trace and is never split.
    const turns = markSet(
      traceTurn ? turnAll : turnAll.filter((m) => ids.has(m.id)),
    );
    for (const s of members) {
      conversation.set(s.spanId, resolve(node(s), conv));
      turn.set(s.spanId, resolve(node(s), turns));
    }
  }

  // Counted LLM spans: LLM spans without a direct LLM child that reports tokens.
  const parentsWithLlmTokens = new Set(
    spans
      .filter((s) => isLlm(s) && reportsTokens(s) && s.parentSpanId !== null)
      .map((s) => s.parentSpanId!),
  );
  const counted = ordered.filter(
    (s) => isLlm(s) && !parentsWithLlmTokens.has(s.spanId),
  );

  const labels = new Map<string, SpanLabel>();
  for (const s of spans) {
    labels.set(s.spanId, {
      spanId: s.spanId,
      conversation: labeled(conversation.get(s.spanId)!),
      run: labeled(run.get(s.spanId)!),
      step: labeled(step.get(s.spanId)!),
      turn: labeled(turn.get(s.spanId)!),
    });
  }

  const userOf = (conv: Labeled, own: LabelSpan): string | null => {
    if (conv.value === null) return own.endUserRef;
    const carriers = convAll.filter((m) => m.value === conv.value);
    for (const c of carriers) {
      const u = byId.get(c.id)!.endUserRef;
      if (u !== null) return u;
    }
    return own.endUserRef;
  };

  const extent = (members: LabelSpan[]) => {
    const starts = members.filter((s) => times.get(s.spanId)!.start !== null);
    const ends = members.filter((s) => times.get(s.spanId)!.end !== null);
    const first = starts.sort(byStart)[0]?.startedAt ?? null;
    const last =
      ends.sort(
        (a, b) => times.get(b.spanId)!.end! - times.get(a.spanId)!.end!,
      )[0]?.endedAt ?? null;
    return { first, last };
  };

  const countedByTurn = new Map<string, LabelSpan[]>();
  for (const s of counted) {
    const turnId = labels.get(s.spanId)!.turn.value;
    if (turnId === null) continue;
    const list = countedByTurn.get(turnId);
    if (list) list.push(s);
    else countedByTurn.set(turnId, [s]);
  }

  const turns: TraceTurn[] = turnSpans.map((t) => {
    const mine = countedByTurn.get(t.spanId) ?? [];
    const reporting = mine.filter(reportsTokens);
    const own = reporting.length === 0;
    const label = labels.get(t.spanId)!;
    const span = traceTurn
      ? extent(spans)
      : { first: t.startedAt, last: t.endedAt };
    return {
      turnSpanId: t.spanId,
      traceTurn,
      startedAt: span.first,
      endedAt: span.last,
      status: t.status,
      conversation: label.conversation,
      endUser: userOf(label.conversation, t),
      agent: t.agentName,
      step: label.step,
      tokensIn: own ? t.llmTokensIn : sum(reporting.map((s) => s.llmTokensIn)),
      tokensOut: own
        ? t.llmTokensOut
        : sum(reporting.map((s) => s.llmTokensOut)),
      model: mine[0]?.llmModel ?? null,
      countedLlmSpanIds: mine.map((s) => s.spanId),
    };
  });
  turns.sort((a, b) =>
    byStart(byId.get(a.turnSpanId)!, byId.get(b.turnSpanId)!),
  );

  return {
    spans: labels,
    turns,
    countedLlmSpanIds: counted.map((s) => s.spanId),
  };
}

function sum(values: (number | null)[]): number | null {
  const present = values.filter((v): v is number => v !== null);
  return present.length === 0 ? null : present.reduce((a, b) => a + b, 0);
}
