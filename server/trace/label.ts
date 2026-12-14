import type { SpanRow } from "./trace.repo";

/** The columns of the latest version of a span that the per-trace rules read. */
export type LabelSpan = Pick<
  SpanRow,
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
  | "toolKind"
  | "agentName"
  | "agentKey"
  | "llmOperation"
  | "llmModel"
  | "llmTokensIn"
  | "llmTokensOut"
>;

/** The rule that decided a label: 0 own value, 1 one mark in the trace, 2 time containment, 3 none. */
type LabelRule = 0 | 1 | 2 | 3;

/**
 * A label and the rule that decided it. `value` is null only under rule 3. `inherited` is true
 * when the span sits in a step with no mark of its own and took the value from a mark outside
 * the step that contains it in time (always with rule 2).
 */
interface Labeled {
  value: string | null;
  rule: LabelRule;
  inherited: boolean;
}

/** The four labels of one span. `step` and `turn` hold span ids. */
interface SpanLabel {
  spanId: string;
  conversation: Labeled;
  run: Labeled;
  step: Labeled;
  turn: Labeled;
}

/** One turn of a trace. */
export interface TraceTurn {
  /** The turn span; for a trace turn its earliest parentless span; for a step turn the step span. */
  turnSpanId: string;
  /** True when the trace has no agent turn span and is itself the turn. */
  traceTurn: boolean;
  /** True when the turn is a step with LLM or tool activity and no agent above or inside it. */
  stepTurn: boolean;
  startedAt: string | null;
  endedAt: string | null;
  status: string;
  conversation: Labeled;
  endUser: string | null;
  /** The agent id: `agent_name`, else `agent_key`. The one definition of an agent (`agentIdSql`). */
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

/** A pipeline step span: it carries `ctxflow.step.name`. */
const isStep = (s: LabelSpan) => s.stepName !== null;
const isAgent = (s: LabelSpan) => s.turnKind === "agent";
/** A tool call is a span with `ctxflow.tool.kind`; a tool can have no name. */
const isTool = (s: LabelSpan) => s.toolKind !== null;
const isLlm = (s: LabelSpan) => s.llmOperation !== null;
const reportsTokens = (s: LabelSpan) =>
  s.llmTokensIn !== null || s.llmTokensOut !== null;

/** The marks that contain `s` in time (a mark never contains itself). Null times contain nothing. */
function containersOf(
  s: { id: string; start: number | null; end: number | null },
  marks: Mark[],
): Mark[] {
  if (s.start === null || s.end === null) return [];
  const out: Mark[] = [];
  for (const m of marks) {
    if (m.id === s.id || m.start === null || m.end === null) continue;
    if (m.start <= s.start && m.end >= s.end) out.push(m);
  }
  return out;
}

/**
 * Rule 2: the innermost of the containers of a span. Innermost: the latest start, then the
 * earliest end, then the lowest id. The containers must nest: the innermost has the smallest end
 * of all of them. Two owner decisions relax that, and only that:
 * - zero-length boundary: the containers do not nest only because they touch at one instant
 *   (an earlier one ends exactly where the innermost starts, so the span is a point there); the
 *   latest start wins;
 * - same value: every container holds the same value, so the answer is that value whichever is
 *   innermost.
 * Otherwise the containers overlap and the answer is null (rule 3).
 */
function innermost(containers: Mark[]): Mark | null {
  let best: Mark | null = null;
  let minEnd = Infinity;
  for (const m of containers) {
    if (m.end! < minEnd) minEnd = m.end!;
    if (
      best === null ||
      m.start! > best.start! ||
      (m.start === best.start &&
        (m.end! < best.end! || (m.end === best.end && m.id < best.id)))
    )
      best = m;
  }
  if (best === null) return null;
  if (best.end === minEnd) return best;
  if (containers.every((m) => m.end! >= best.end! || m.end === best.start)) {
    return best;
  }
  if (containers.every((m) => m.value === best.value)) return best;
  return null;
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
  inherited?: boolean;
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
  const mark = innermost(containersOf(s, set.marks));
  return mark ? { mark, rule: 2 } : { mark: null, rule: 3 };
}

/**
 * Inheritance into a step: a step with no mark of a dimension of its own takes the mark from the
 * outer marks that contain it in time (rules 1-2, labelled rule 2 and `inherited`).
 */
function inherit(step: Mark, outer: MarkSet): Resolved | null {
  const mark = innermost(containersOf(step, outer.marks));
  return mark ? { mark, rule: 2, inherited: true } : null;
}

const labeled = (r: Resolved): Labeled => ({
  value: r.mark?.value ?? null,
  rule: r.rule,
  inherited: r.inherited === true,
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
    if (a.spanId === b.spanId) return 0;
    return a.spanId < b.spanId ? -1 : 1;
  };
}

/**
 * Turn spans: an agent span that is not a sub-agent. An agent is a sub-agent when its direct parent
 * is an agent or a tool span (the one-hop rule), or when another agent span of the trace contains it in
 * time (unless its parent is a step span) (an agent below a chain span of another agent, as the nodes of a LangGraph graph are). Of two agent
 * spans with the same interval the one with the lower id contains the other.
 * A trace with no turn span but with activity is one turn on its earliest parentless span.
 */
function turnMarks(
  spans: LabelSpan[],
  byId: Map<string, LabelSpan>,
  byStart: (a: LabelSpan, b: LabelSpan) => number,
  times: Times,
): { marks: LabelSpan[]; traceTurn: boolean } {
  const allAgents = spans.filter(isAgent);
  const containedInAgent = (s: LabelSpan): boolean => {
    // An agent that starts a step is a turn of the step.
    const parent =
      s.parentSpanId === null ? undefined : byId.get(s.parentSpanId);
    if (parent !== undefined && isStep(parent)) return false;
    const t = times.get(s.spanId)!;
    if (t.start === null || t.end === null) return false;
    return allAgents.some((c) => {
      const o = times.get(c.spanId)!;
      if (c.spanId === s.spanId || o.start === null || o.end === null)
        return false;
      if (o.start > t.start! || o.end < t.end!) return false;
      return o.start < t.start! || o.end > t.end! || c.spanId < s.spanId;
    });
  };
  const agents = allAgents.filter(
    (s) =>
      !((p) => p !== undefined && (isAgent(p) || isTool(p)))(
        s.parentSpanId === null ? undefined : byId.get(s.parentSpanId),
      ) && !containedInAgent(s),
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
 * Labels one trace (`spans`: the latest versions of its spans). Pure: no I/O, no clock.
 *
 * Value dimensions (conversation, run, end user) use rules 0-3 over the carriers (spans with the column
 * set). Span dimensions (step, turn) use the same rules over the marking spans: a step span
 * is `isStep`; a turn span is an agent span whose direct parent is not an agent or a tool
 * (the one-hop sub-agent rule), or, with activity and no such span, the trace itself (fallback turn).
 * Steps split the trace: with more than one step span, the conversation and turn rules run
 * inside each step (the spans in no step form one "outside" segment); the run rules run over the
 * whole trace. Per step and per dimension (conversation, turn), in this order:
 * (a) the step has marks of its own: rules 0-3 inside it;
 * (b) else the outer marks that contain the step span in time give it their value (`inherit`);
 * (c) else, for the turn only, a step with LLM or tool activity is a turn itself (`stepTurn`).
 * A mark inside step A is never seen from step B.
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

  // End user (value dimension, whole trace): the user is a property of the trace, so a span with
  // no mark of its own takes the trace's user even when the mark sits on another service's span.
  const userMarks = ordered
    .filter((s) => s.endUserRef !== null)
    .map((s) => markOf(s, s.endUserRef!));
  const userSet = markSet(userMarks);

  // Conversation and turn, per segment (the steps split the trace).
  const { marks: turnSpans, traceTurn } = turnMarks(
    spans,
    byId,
    byStart,
    times,
  );
  const convAll = ordered
    .filter((s) => s.conversationKey !== null)
    .map((s) => markOf(s, s.conversationKey!));
  const turnAll = turnSpans.map((s) => markOf(s, s.spanId));
  const segments = groupBySegment(ordered, stepMarks, step);
  const conversation = new Map<string, Resolved>();
  const turn = new Map<string, Resolved>();
  const stepTurns: LabelSpan[] = [];
  const outerIds = new Set((segments.get(null) ?? []).map((s) => s.spanId));
  const marks: SegmentMarks = {
    stepMarks,
    convAll,
    turnAll,
    traceTurn,
    outerConv: markSet(convAll.filter((m) => outerIds.has(m.id))),
    outerTurns: markSet(turnAll.filter((m) => outerIds.has(m.id))),
  };
  for (const [key, members] of segments) {
    const asStepTurn = labelSegment(
      { key, members, marks, node },
      conversation,
      turn,
    );
    if (asStepTurn) stepTurns.push(byId.get(key!)!);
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

  const turns = turnsOf({
    spans,
    byId,
    times,
    byStart,
    labels,
    counted,
    userSet,
    node,
    turnSpans,
    stepTurns,
    traceTurn,
  });
  return {
    spans: labels,
    turns,
    countedLlmSpanIds: counted.map((s) => s.spanId),
  };
}

/** The spans of a trace grouped by the step they sit in (`null`: in no step); one group when the trace has at most one step. */
function groupBySegment(
  ordered: LabelSpan[],
  stepMarks: Mark[],
  step: Map<string, Resolved>,
): Map<string | null, LabelSpan[]> {
  const segments = new Map<string | null, LabelSpan[]>();
  for (const s of ordered) {
    const key =
      stepMarks.length > 1 ? (step.get(s.spanId)!.mark?.id ?? null) : null;
    const members = segments.get(key);
    if (members) members.push(s);
    else segments.set(key, [s]);
  }
  return segments;
}

/** The marks of the conversation and turn dimensions over a whole trace. */
interface SegmentMarks {
  stepMarks: Mark[];
  convAll: Mark[];
  turnAll: Mark[];
  traceTurn: boolean;
  outerConv: MarkSet;
  outerTurns: MarkSet;
}

/** One segment of a trace: its step key (`null` for the spans in no step) and its spans. */
interface Segment {
  key: string | null;
  members: LabelSpan[];
  marks: SegmentMarks;
  node: (s: LabelSpan) => {
    id: string;
    start: number | null;
    end: number | null;
  };
}

/** The turn of a span: inherited, else the step itself when the step is a turn, else the rules over the segment marks. */
function turnResolved(
  s: LabelSpan,
  segment: Segment,
  stepMark: Mark | undefined,
  inherited: Resolved | null,
  turns: MarkSet,
  asStepTurn: boolean,
): Resolved {
  if (inherited !== null) return inherited;
  if (asStepTurn && stepMark !== undefined) {
    return { mark: stepMark, rule: s.spanId === segment.key ? 0 : 1 };
  }
  return resolve(segment.node(s), turns);
}

/**
 * Sets the conversation and turn of the spans of one segment (rules 0-3 inside it; a step with no
 * mark of a dimension inherits from the outer marks that contain it). Returns true when the step of
 * the segment is a turn itself (a step with LLM or tool activity and no turn).
 */
function labelSegment(
  segment: Segment,
  conversation: Map<string, Resolved>,
  turn: Map<string, Resolved>,
): boolean {
  const { key, members, marks, node } = segment;
  const ids = new Set(members.map((s) => s.spanId));
  const convMarks = marks.convAll.filter((m) => ids.has(m.id));
  // A trace turn covers the whole trace and is never split.
  const turnMarkList = marks.traceTurn
    ? marks.turnAll
    : marks.turnAll.filter((m) => ids.has(m.id));
  const conv = markSet(convMarks);
  const turns = markSet(turnMarkList);
  const stepMark =
    key === null ? undefined : marks.stepMarks.find((m) => m.id === key);
  const convInherited =
    stepMark && convMarks.length === 0
      ? inherit(stepMark, marks.outerConv)
      : null;
  const turnInherited =
    stepMark && !marks.traceTurn && turnMarkList.length === 0
      ? inherit(stepMark, marks.outerTurns)
      : null;
  const asStepTurn =
    stepMark !== undefined &&
    !marks.traceTurn &&
    turnMarkList.length === 0 &&
    turnInherited === null &&
    members.some((s) => isLlm(s) || isTool(s));
  for (const s of members) {
    conversation.set(s.spanId, convInherited ?? resolve(node(s), conv));
    turn.set(
      s.spanId,
      turnResolved(s, segment, stepMark, turnInherited, turns, asStepTurn),
    );
  }
  return asStepTurn;
}

/** What the turn rows of a trace are built from. */
interface TurnsInput {
  spans: LabelSpan[];
  byId: Map<string, LabelSpan>;
  times: Times;
  byStart: (a: LabelSpan, b: LabelSpan) => number;
  labels: Map<string, SpanLabel>;
  counted: LabelSpan[];
  userSet: MarkSet;
  node: (s: LabelSpan) => {
    id: string;
    start: number | null;
    end: number | null;
  };
  turnSpans: LabelSpan[];
  stepTurns: LabelSpan[];
  traceTurn: boolean;
}

/** First start and last end of a set of spans. */
function extentOf(
  members: LabelSpan[],
  times: Times,
  byStart: (a: LabelSpan, b: LabelSpan) => number,
) {
  const starts = members.filter((s) => times.get(s.spanId)!.start !== null);
  const ends = members.filter((s) => times.get(s.spanId)!.end !== null);
  const first = starts.sort(byStart)[0]?.startedAt ?? null;
  const last =
    ends.sort(
      (a, b) => times.get(b.spanId)!.end! - times.get(a.spanId)!.end!,
    )[0]?.endedAt ?? null;
  return { first, last };
}

/** The turns of a trace, in the order of their spans. */
function turnsOf(input: TurnsInput): TraceTurn[] {
  const {
    spans,
    byId,
    times,
    byStart,
    labels,
    counted,
    userSet,
    node,
    traceTurn,
  } = input;
  const countedByTurn = new Map<string, LabelSpan[]>();
  for (const s of counted) {
    const turnId = labels.get(s.spanId)!.turn.value;
    if (turnId === null) continue;
    const list = countedByTurn.get(turnId);
    if (list) list.push(s);
    else countedByTurn.set(turnId, [s]);
  }
  const turnList = [
    ...input.turnSpans.map((t) => ({ span: t, stepTurn: false })),
    ...input.stepTurns.map((t) => ({ span: t, stepTurn: true })),
  ];
  const turns: TraceTurn[] = turnList.map(({ span: t, stepTurn }) => {
    const mine = countedByTurn.get(t.spanId) ?? [];
    const reporting = mine.filter(reportsTokens);
    const own = reporting.length === 0;
    const label = labels.get(t.spanId)!;
    const span = traceTurn
      ? extentOf(spans, times, byStart)
      : { first: t.startedAt, last: t.endedAt };
    return {
      turnSpanId: t.spanId,
      traceTurn,
      stepTurn,
      startedAt: span.first,
      endedAt: span.last,
      status: t.status,
      conversation: label.conversation,
      endUser: resolve(node(t), userSet).mark?.value ?? null,
      agent: t.agentName ?? t.agentKey,
      step: label.step,
      tokensIn: own ? t.llmTokensIn : sum(reporting.map((s) => s.llmTokensIn)),
      tokensOut: own
        ? t.llmTokensOut
        : sum(reporting.map((s) => s.llmTokensOut)),
      model: mine.find((s) => s.llmModel !== null)?.llmModel ?? null,
      countedLlmSpanIds: mine.map((s) => s.spanId),
    };
  });
  turns.sort((a, b) =>
    byStart(byId.get(a.turnSpanId)!, byId.get(b.turnSpanId)!),
  );
  return turns;
}

function sum(values: (number | null)[]): number | null {
  const present = values.filter((v): v is number => v !== null);
  return present.length === 0 ? null : present.reduce((a, b) => a + b, 0);
}
