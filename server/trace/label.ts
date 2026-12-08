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
  /^(\d{4}-\d\d-\d\d)[ T](\d\d:\d\d:\d\d)(?:\.(\d+))?(Z|[+-]\d\d(?::?\d\d)?)?$/;

/** Microseconds since the epoch of a timestamp text (Postgres or ISO), or null when absent or invalid. */
function micros(value: string | null): number | null {
  if (value === null) return null;
  const m = TIME.exec(value);
  if (!m) return null;
  const fraction = (m[3] ?? "").padEnd(6, "0").slice(0, 6);
  let zone = m[4] ?? "Z";
  if (/^[+-]\d\d$/.test(zone)) zone += ":00";
  else if (/^[+-]\d\d\d\d$/.test(zone))
    zone = `${zone.slice(0, 3)}:${zone.slice(3)}`;
  const ms = Date.parse(`${m[1]}T${m[2]}${zone}`);
  return Number.isNaN(ms) ? null : ms * 1000 + Number(fraction);
}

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
  const containers = marks.filter(
    (m) =>
      m.id !== s.id &&
      m.start !== null &&
      m.end !== null &&
      m.start <= s.start! &&
      m.end >= s.end!,
  );
  if (containers.length === 0) return null;
  containers.sort(
    (a, b) =>
      b.start! - a.start! ||
      a.end! - b.end! ||
      (a.id < b.id ? -1 : a.id > b.id ? 1 : 0),
  );
  const best = containers[0]!;
  const minEnd = Math.min(...containers.map((m) => m.end!));
  return best.end === minEnd ? best : null;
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
  marks: Mark[],
): Resolved {
  const own = marks.find((m) => m.id === s.id);
  if (own) return { mark: own, rule: 0 };
  if (marks.length === 0) return { mark: null, rule: 3 };
  if (new Set(marks.map((m) => m.value)).size === 1) {
    return { mark: marks[0]!, rule: 1 };
  }
  const mark = innermost(s, marks);
  return mark ? { mark, rule: 2 } : { mark: null, rule: 3 };
}

const labeled = (r: Resolved): Labeled => ({
  value: r.mark?.value ?? null,
  rule: r.rule,
});

/** Spans ordered by start (nulls last), then id: the order of every "first" in the rules. */
function byStart(a: LabelSpan, b: LabelSpan): number {
  const x = micros(a.startedAt);
  const y = micros(b.startedAt);
  if (x !== y) {
    if (x === null) return 1;
    if (y === null) return -1;
    return x - y;
  }
  return a.spanId < b.spanId ? -1 : a.spanId > b.spanId ? 1 : 0;
}

/**
 * Turn spans: an agent span whose direct parent is not an agent or a tool span (P3, one hop).
 * A trace with no turn span but with activity is one turn on its earliest parentless span.
 */
function turnMarks(
  spans: LabelSpan[],
  byId: Map<string, LabelSpan>,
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
 * has `step_name`; a turn span is an agent span whose direct parent is not an agent or a tool
 * (P3), or, in a trace with activity and no such span, the trace itself (fallback turn).
 * P1: with more than one step span, the conversation and turn rules run inside each step (the
 * spans in no step form one more segment); the run rules always run over the whole trace.
 * Tokens of a turn: the counted LLM spans of the turn, or the turn span's own usage when none
 * of them reports tokens; the model is the first counted LLM span's.
 */
export function labelTrace(spans: LabelSpan[]): TraceLabels {
  const byId = new Map(spans.map((s) => [s.spanId, s]));
  const node = (s: LabelSpan) => ({
    id: s.spanId,
    start: micros(s.startedAt),
    end: micros(s.endedAt),
  });
  const markOf = (s: LabelSpan, value: string): Mark => ({
    ...node(s),
    value,
  });
  const ordered = [...spans].sort(byStart);

  // Step (span dimension, rules 0-3 over the whole trace).
  const stepMarks = ordered
    .filter((s) => s.stepName !== null)
    .map((s) => markOf(s, s.spanId));
  const step = new Map(
    spans.map((s) => [s.spanId, resolve(node(s), stepMarks)]),
  );

  // Run (value dimension, whole trace).
  const runMarks = ordered
    .filter((s) => s.pipelineRef !== null)
    .map((s) => markOf(s, s.pipelineRef!));
  const run = new Map(spans.map((s) => [s.spanId, resolve(node(s), runMarks)]));

  // Conversation and turn, per segment under P1.
  const { marks: turnSpans, traceTurn } = turnMarks(spans, byId);
  const convAll = ordered
    .filter((s) => s.conversationKey !== null)
    .map((s) => markOf(s, s.conversationKey!));
  const turnAll = turnSpans.map((s) => markOf(s, s.spanId));
  const segmentOf = (s: LabelSpan) =>
    stepMarks.length > 1 ? (step.get(s.spanId)!.mark?.id ?? null) : null;
  const segments = new Map<string | null, LabelSpan[]>();
  for (const s of ordered) {
    const key = segmentOf(s);
    segments.set(key, [...(segments.get(key) ?? []), s]);
  }
  const conversation = new Map<string, Resolved>();
  const turn = new Map<string, Resolved>();
  for (const members of segments.values()) {
    const ids = new Set(members.map((s) => s.spanId));
    const conv = convAll.filter((m) => ids.has(m.id));
    // A trace turn covers the whole trace and is never split.
    const turns = traceTurn ? turnAll : turnAll.filter((m) => ids.has(m.id));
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
    const starts = members.filter((s) => micros(s.startedAt) !== null);
    const ends = members.filter((s) => micros(s.endedAt) !== null);
    const first = starts.sort(byStart)[0]?.startedAt ?? null;
    const last =
      ends.sort((a, b) => micros(b.endedAt)! - micros(a.endedAt)!)[0]
        ?.endedAt ?? null;
    return { first, last };
  };

  const turns: TraceTurn[] = turnSpans.map((t) => {
    const mine = counted.filter(
      (s) => labels.get(s.spanId)!.turn.value === t.spanId,
    );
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
