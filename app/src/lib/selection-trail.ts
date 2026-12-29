/**
 * A turn with selection steps: one row per list of a call, the items of the chips, and the trail
 * from the searches through each step to what was delivered. Pure functions over `turn-rows.ts`.
 */
import { UNNAMED_TOOL } from "#shared/agent-read";
import type {
  AnalyticsToolCallBody as ToolCallView,
  AnalyticsTurnDetailBody as TurnDetail,
  AnalyticsContextItemBody as ContextItemView,
  AnalyticsSelectionBody as Selection,
} from "@/generated/api/types.gen";
import {
  type CallRow,
  type ChunkRow,
  capitalized,
  chunkRowOf,
  durationOf,
  holdsItems,
  isUnidentified,
  itemKeyOf,
  nameRow,
  nounOf,
  statusOf,
} from "@/lib/turn-rows";

/** The items the server lists for a turn with selection steps: delivered, then left out. */
function listedItems(turn: TurnDetail): ContextItemView[] {
  return [...turn.delivered, ...turn.selections.flatMap((s) => s.discarded)];
}

/** A row and the call that holds its item; no call: only a step named it and no text is held. */
export type PlacedRow = ChunkRow & { call: CallRow | null };

/** One stop of the trail: a search, a selection step or what was delivered. */
interface TrailStop {
  id: string;
  /** "8", "−5", "Some", "Failed", "Not known" or "Not counted". */
  figure: string;
  label: string;
  /** The figure in words, for screen readers. */
  spoken: string;
  failed: boolean;
}

/** One selection step: what it left out and what is known about it. */
export interface SelectionGroup {
  id: string;
  name: string;
  status: "ok" | "failed";
  basis: Selection["basis"];
  title: string;
  /** "5 chunks, token budget"; null when the step left nothing out. */
  detail: string | null;
  /** A whole sentence for a step with no list, or about what is not known; null otherwise. */
  note: string | null;
  /** How many rows are listed; 0 has no list. */
  count: number;
  /** "5 chunks": the words of the button that opens the list. */
  countText: string;
  truncated: boolean;
  rows: PlacedRow[];
}

/** The retrieval of a turn with selection steps. */
export interface SelectionTrail {
  /** "2 of 8 retrieved chunks"; null when the turn held no item. */
  heading: string | null;
  /** "Some chunks may not have reached the reranker"; empty when all origins are known. */
  warnings: string[];
  searches: TrailStop[];
  steps: TrailStop[];
  delivered: TrailStop;
  /** What was delivered, in the order of the server. */
  kept: PlacedRow[];
  /** Nothing was delivered at all; a list that is only empty here says nothing. */
  nothingDelivered: boolean;
  /** Why the figures leave items out; null when every item can be identified. */
  uncounted: string | null;
  /** "Only the first 200 delivered chunks are listed."; null when the list is whole. */
  keptTruncated: string | null;
  /** The steps, the last one first: the nearest to what was delivered. */
  groups: SelectionGroup[];
}

/** "a", "a and b", "a, b and c". */
function listed(names: readonly string[]): string {
  if (names.length < 2) return names.join("");
  return `${names.slice(0, -1).join(", ")} and ${names.at(-1) ?? ""}`;
}

const stepIdsOf = (turn: TurnDetail): Set<string> =>
  new Set(turn.selections.map((s) => s.id));

/** Whether two spans hold one list: the two sides of a call, or a retriever and what wraps it. */
function sameList(a: ToolCallView, b: ToolCallView): boolean {
  const items = (s: ToolCallView) => s.contextItems.map(itemKeyOf).join("\n");
  return items(a) === items(b);
}

/** The spans of a call that hold items, one group per list: the searches, then each step. */
function listsOf(
  spans: ToolCallView[],
  stepIds: ReadonlySet<string>,
): ToolCallView[][] {
  const others = spans.filter((s) => holdsItems(s) && !stepIds.has(s.id));
  // A span with no items next to one with them is a wrapper or an inner step of that search.
  const own = others.filter((s) => s.contextItems.length > 0);
  const lists: ToolCallView[][] = [];
  for (const span of own.length > 0 ? own : others) {
    const twin = lists.find((l) => l.some((s) => sameList(s, span)));
    if (twin) twin.push(span);
    else lists.push([span]);
  }
  const steps = spans.filter((s) => stepIds.has(s.id));
  return [...lists, ...steps.map((s) => [s])];
}

/** The row of one list of a call: its figures and its items are those of its spans. */
function listRow(
  call: CallRow,
  spans: ToolCallView[],
  stepIds: ReadonlySet<string>,
): CallRow {
  const [first] = spans;
  if (first === undefined) return call;
  const named = nameRow(spans).toolName;
  // A search with no name of its own is known by the tool it ran in; a step keeps its own.
  const inherits = named === UNNAMED_TOOL && !stepIds.has(first.id);
  return {
    ...call,
    id: first.id,
    name: inherits ? call.name : named,
    status: statusOf(spans),
    durationMs: durationOf(spans),
    spans,
    tool: false,
    retrieval: spans.some(holdsItems),
    chunks: first.contextItems.map((item) => chunkRowOf(item)),
    truncated: first.contextItemsTruncated,
    activity: { operations: [], writes: [], transport: [] },
  };
}

/** A call with one list and no step inside another span is its own row: it is returned as is. */
function rowsOfCall(call: CallRow, stepIds: ReadonlySet<string>): CallRow[] {
  const lists = listsOf(call.spans, stepIds);
  const stepInside =
    call.spans.length > 1 && call.spans.some((s) => stepIds.has(s.id));
  if (lists.length <= 1 && !stepInside) return [call];
  return lists.map((spans) => listRow(call, spans, stepIds));
}

/**
 * The calls as the retrieval of a turn with selection steps reads them: one call can hold several
 * lists (a tool with a retriever and a reranker inside), so each search and each step is a row.
 */
export function itemRows(turn: TurnDetail, calls: CallRow[]): CallRow[] {
  if (turn.selections.length === 0) return calls;
  const stepIds = stepIdsOf(turn);
  return calls.flatMap((c) => rowsOfCall(c, stepIds));
}

/** The rows that are no selection step and returned or searched for items. */
export function searchRows(turn: TurnDetail, rows: CallRow[]): CallRow[] {
  const stepIds = stepIdsOf(turn);
  return rows.filter(
    (c) => c.retrieval && !c.spans.some((s) => stepIds.has(s.id)),
  );
}

/** What the trail reads of the turn's calls. */
interface TrailContext {
  /** Searches first: their row is the one with the text and the chain of an item. */
  calls: CallRow[];
  /** The row of each span, to name an earlier result and to know what a step kept. */
  bySpan: Map<string, CallRow>;
  names: Map<string, string>;
  /** `kind:ref` of the delivered items the server lists. */
  delivered: Set<string>;
}

function trailContext(
  turn: TurnDetail,
  searches: CallRow[],
  rows: CallRow[],
  all: CallRow[],
) {
  const calls = [...searches, ...rows.filter((c) => !searches.includes(c))];
  // A span with no list of its own stands for its call.
  const bySpan = new Map(
    [...all, ...rows].flatMap((c) => c.spans.map((s) => [s.id, c] as const)),
  );
  const names = new Map([
    // A search with no name is left out: the sentence then says "an earlier result".
    ...[...bySpan]
      .filter(([, c]) => c.name !== UNNAMED_TOOL)
      .map(([id, c]) => [id, c.name] as const),
    ...turn.selections.map((s) => [s.id, s.name] as const),
  ]);
  const delivered = new Set(turn.delivered.map(itemKeyOf));
  return { calls, bySpan, names, delivered } satisfies TrailContext;
}

/**
 * The row of an item the server lists, placed on a call that holds it, so that its text and chain
 * open: the call with it at the same rank, else any call with it (at the rank it has there).
 */
function placed(item: ContextItemView, context: TrailContext): PlacedRow {
  const held = context.calls.flatMap((call) =>
    call.chunks
      .filter((r) => itemKeyOf(r.item) === itemKeyOf(item))
      .map((r) => ({ call, rank: r.item.rank })),
  );
  const hit = held.find((h) => h.rank === item.rank) ?? held[0];
  if (hit === undefined) return { ...chunkRowOf(item), call: null };
  return { ...chunkRowOf({ ...item, rank: hit.rank }), call: hit.call };
}

/**
 * A step that did not say what it received, about the earlier results it may not have had: what
 * it says of them is only what the rows show.
 */
function unsureNote(step: Selection, context: TrailContext): string | null {
  if (step.unsureOrigins.length === 0) return null;
  const names = [
    ...new Set(
      step.unsureOrigins.map((id) => {
        const name = context.names.get(id) ?? "an earlier result";
        return name === step.name ? `an earlier ${name}` : name;
      }),
    ),
  ];
  if (step.unsureOriginsTruncated) names.push("other results");
  const origins = step.unsureOrigins.flatMap(
    (id) => context.bySpan.get(id)?.chunks ?? [],
  );
  const items = origins.map((r) => r.item);
  const output = context.bySpan.get(step.id)?.chunks ?? [];
  const kept = new Set(output.map((r) => itemKeyOf(r.item)));
  // An unidentified item matches nothing, so "kept none of them" cannot be told.
  const unknowable = [...items, ...output.map((r) => r.item)].some(
    isUnidentified,
  );
  const first =
    unknowable || origins.some((r) => kept.has(itemKeyOf(r.item)))
      ? `${step.name} did not say what it received, so it is not known whether the ${nounOf(items, 2)} of ${listed(names)} reached it.`
      : `${step.name} kept none of the ${nounOf(items, 2)} of ${listed(names)} (${items.length}) and did not say what it received.`;
  const allDelivered = items.every((i) => context.delivered.has(itemKeyOf(i)));
  return allDelivered
    ? `${first} Those ${nounOf(items, 2)} stay as delivered.`
    : first;
}

/** The sentence of a step that lists nothing. */
function emptyNote(step: Selection, failed: boolean): string {
  if (failed) return `${step.name} failed and discarded nothing.`;
  if (step.basis !== "unknown") return `${step.name} discarded nothing.`;
  return step.received === null
    ? `${step.name} does not report what it received, so nothing is counted as discarded.`
    : `${step.name} did not report what it kept, so nothing is counted as discarded.`;
}

function selectionGroup(
  step: Selection,
  context: TrailContext,
): SelectionGroup {
  const failed = step.status === "error";
  const rows = step.discarded.map((item) => placed(item, context));
  const count = rows.length;
  const countText = `${count} ${nounOf(step.discarded, count)}`;
  const total = step.discardedTruncated ? `More than ${countText}` : countText;
  const reason = step.reason === null ? "" : `, ${step.reason}`;
  const unsure = failed ? null : unsureNote(step, context);
  let title = step.name;
  let note = unsure;
  if (count > 0) title = `Discarded by ${step.name}`;
  else note ??= emptyNote(step, failed);
  const why =
    count === 0 && step.reason !== null ? ` Reason: ${step.reason}.` : "";
  return {
    id: step.id,
    name: step.name,
    status: failed ? "failed" : "ok",
    basis: step.basis,
    title,
    detail: count > 0 ? `${total}${reason}` : null,
    note: note === null ? null : `${note}${why}`,
    count,
    countText,
    truncated: step.discardedTruncated,
    rows,
  };
}

function stepStop(group: SelectionGroup, name: string): TrailStop {
  const stop = { id: group.id, label: name, failed: group.status === "failed" };
  if (stop.failed) return { ...stop, figure: "Failed", spoken: "failed" };
  if (group.basis === "unknown")
    return {
      ...stop,
      figure: "Not known",
      spoken: "what it discarded is not known",
    };
  const plus = group.truncated ? "+" : "";
  const least = group.truncated ? "at least " : "";
  return {
    ...stop,
    figure: group.count === 0 ? "0" : `−${group.count}${plus}`,
    spoken: `discarded ${least}${group.count}`,
  };
}

/**
 * The stop of the items that no search of the turn accounts for; none when there are none. With
 * no search recorded its figure is the server's; next to searches no number can be told (the same
 * text can be under an id and under its hash), so it only says there are some.
 */
function otherStop(turn: TurnDetail, searches: CallRow[]): TrailStop[] {
  if (turn.retrievedItems === 0) return [];
  const stop = { id: "unrecorded", failed: false };
  const label = "Retrieved, no search recorded";
  if (searches.length === 0) {
    const figure = String(turn.retrievedItems);
    return turn.retrievedComplete
      ? [{ ...stop, figure, label, spoken: `${figure} retrieved` }]
      : [
          {
            ...stop,
            figure: "Not known",
            label: "Retrieved",
            spoken: "number retrieved not known",
          },
        ];
  }
  if (searches.some((c) => c.truncated)) return [];
  const seen = new Set(
    searches.flatMap((c) => c.chunks.map((r) => itemKeyOf(r.item))),
  );
  const more = listedItems(turn).some(
    (i) => !isUnidentified(i) && !seen.has(itemKeyOf(i)),
  );
  return more
    ? [{ ...stop, figure: "Some", label, spoken: "some retrieved" }]
    : [];
}

/** The searches of the trail; items that only a step held get a stop of their own. */
function searchStops(turn: TurnDetail, searches: CallRow[]): TrailStop[] {
  const stops = searches.map((c): TrailStop => {
    const failed = c.status === "failed";
    const count = `${c.chunks.length}${c.truncated ? "+" : ""}`;
    return {
      id: c.id,
      figure: failed ? "Failed" : count,
      label: c.name === UNNAMED_TOOL ? "Retrieved" : `Retrieved, ${c.name}`,
      spoken: failed ? "failed" : `${count} retrieved`,
      failed,
    };
  });
  return [...stops, ...otherStop(turn, searches)];
}

/**
 * The calls as the chips of a turn list them: a selection step names only the items no other call
 * before it named, under the ref the server lists them with, so an item is not listed again by each
 * step that passed it on (nor under the hash of its text).
 */
export function chipCalls(turn: TurnDetail, calls: CallRow[]): CallRow[] {
  const stepIds = stepIdsOf(turn);
  const isStep = (c: CallRow) => c.spans.some((s) => stepIds.has(s.id));
  const named = new Set(
    itemRows(turn, calls)
      .filter((c) => !isStep(c))
      .flatMap((c) => c.chunks.map((r) => itemKeyOf(r.item))),
  );
  const listed = new Set(listedItems(turn).map(itemKeyOf));
  const newItems = (c: CallRow): CallRow => {
    if (!isStep(c)) return c;
    const chunks = c.chunks.filter(
      (r) =>
        (isUnidentified(r.item) || listed.has(itemKeyOf(r.item))) &&
        !named.has(itemKeyOf(r.item)),
    );
    for (const r of chunks) named.add(itemKeyOf(r.item));
    return { ...c, chunks };
  };
  if (turn.selections.length === 0) return calls;
  return calls.flatMap((call) => {
    const rows = rowsOfCall(call, stepIds);
    // A call split in lists still names its tool and its operations, after the items.
    const whole = rows[0] === call ? [] : [{ ...call, chunks: [] }];
    return [...rows.map(newItems), ...whole];
  });
}

/** "2 of 8 retrieved chunks", or what is known when the number retrieved is not. */
function trailHeading(
  turn: TurnDetail,
  items: readonly { kind: string }[],
  searched: boolean,
): string | null {
  const { retrievedItems: retrieved, deliveredItems: delivered } = turn;
  if (retrieved === 0) return null;
  if (!turn.retrievedComplete) {
    if (searched) {
      return `${delivered} delivered, at least ${retrieved} retrieved`;
    }
    return `${delivered} ${nounOf(items, delivered)} delivered, number retrieved not known`;
  }
  return retrieved === delivered
    ? `${delivered} ${nounOf(items, delivered)}`
    : `${delivered} of ${retrieved} retrieved ${nounOf(items, retrieved)}`;
}

/**
 * The unidentified items of the searches and of the steps that did not fail, as the server leaves
 * them out; the same one can be in several.
 */
export function uncountedItems(turn: TurnDetail, calls: CallRow[]) {
  const failed = new Set(
    turn.selections.filter((s) => s.status === "error").map((s) => s.id),
  );
  return [
    ...calls
      .filter((c) => c.retrieval && !c.spans.some((s) => failed.has(s.id)))
      .flatMap((c) => c.chunks.map((r) => r.item)),
    // A failed step discards nothing.
    ...turn.selections.flatMap((s) => s.discarded),
  ].filter(isUnidentified);
}

/** The trail of a turn with selection steps; null for a turn without them, which reads as before. */
export function selectionTrail(
  turn: TurnDetail,
  calls: CallRow[],
): SelectionTrail | null {
  if (turn.selections.length === 0) return null;
  const rows = itemRows(turn, calls);
  const searches = searchRows(turn, rows);
  const context = trailContext(turn, searches, rows, calls);
  const groups = turn.selections.map((s) => selectionGroup(s, context));
  const items = listedItems(turn);
  const delivered = turn.deliveredItems;
  const uncounted = uncountedItems(turn, rows);
  // Nothing countable was held: "0 delivered" would say something about items nobody counted.
  const countless = turn.retrievedItems === 0 && uncounted.length > 0;
  const unsure = turn.selections.filter(
    (s) => s.status !== "error" && s.unsureOrigins.length > 0,
  );
  return {
    heading: trailHeading(turn, items, searches.length > 0),
    warnings: [
      ...new Set(
        unsure.map(
          (s) => `Some ${nounOf(items, 2)} may not have reached ${s.name}`,
        ),
      ),
    ],
    searches: searchStops(turn, searches),
    steps: turn.selections.flatMap((s, i) => {
      const group = groups[i];
      return group === undefined ? [] : [stepStop(group, s.name)];
    }),
    delivered: {
      id: "delivered",
      figure: countless ? "Not counted" : String(delivered),
      label: "Delivered",
      spoken: countless ? "not counted" : `${delivered} delivered`,
      failed: false,
    },
    kept: turn.delivered.map((i) => placed(i, context)),
    nothingDelivered: delivered === 0 && uncounted.length === 0,
    uncounted:
      uncounted.length === 0
        ? null
        : `${capitalized(nounOf(uncounted, 2))} sent without an id or text are not counted.`,
    keptTruncated: turn.deliveredTruncated
      ? `Only the first ${turn.delivered.length} delivered ${nounOf(turn.delivered, turn.delivered.length)} are listed.`
      : null,
    groups: groups.toReversed(),
  };
}
