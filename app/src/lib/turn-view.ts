/**
 * View model of a turn: its calls become retrieval rows (one row per chunk) and tool rows (one
 * row per call), a one-line summary and the state of each tab. Pure functions over the read
 * contracts; a state the API does not know stays unknown, never a default.
 */
import type { Component } from "vue";
import { CircleHelp, FileClock, Split, Trash2 } from "@lucide/vue";
import {
  DECLARED_DATA_SOURCE,
  DECLARED_SOURCE_HASH,
  DECLARED_SOURCE_ID,
  DECLARED_SOURCE_VERSION,
  UNNAMED_TOOL,
} from "#shared/agent-read";
import type {
  AnalyticsToolCallBody as ToolCallView,
  AnalyticsTurnDetailBody as TurnDetail,
  AnalyticsOmissionBody as Omission,
  AnalyticsOmissionCounts as OmissionCounts,
  AnalyticsCallActivityBody as CallActivity,
  AnalyticsOperationView as OperationView,
  AnalyticsContextItemBody as ContextItemView,
  AnalyticsSelectionBody as Selection,
} from "@/generated/api/types.gen";
import type { StateTone } from "@/lib/state-tone";
import { chunkParts, displayName } from "#shared/display-name";
import { declaredVersion } from "#shared/version-key";
import { formatMs, versionLabel } from "@/lib/format";

/** `access` of an operation: read, write or unknown. */
type OperationAccess = OperationView["access"];
/** What the app declared with `ctxflow.data.operation`. */
type DeclaredOperation = NonNullable<OperationView["declaredOperation"]>;

/** The one state mark of a chunk row; null when the source is current. */
interface ChunkFlag {
  tone: StateTone;
  icon: Component;
  /** 2-4 words: "Source changed · now v2". */
  label: string;
  /** Icon only (an unknown state): the label stays for screen readers and the tooltip. */
  iconOnly?: boolean;
}

export interface ChunkRow {
  item: ContextItemView;
  /** A row is a chunk of a document, or a record a tool read (D9: no chunk number, no index row). */
  kind: "chunk" | "record";
  /**
   * The name of the item (`displayName`): for a chunk the document (the declared title, else the
   * `source_id`); for a record `<data.source> · <id>` or its declared title. Never empty.
   */
  document: string;
  /** The data source of a record; null for a chunk. */
  dataSource: string | null;
  /** `chunk N` (order of appearance in its document); null for a record and for an item with no id of its own. */
  ordinal: string | null;
  /** The version label of the value the span declared; null when it declared none. */
  version: string | null;
  /** The label of the version served, for the detail: `no version` when the span named none. */
  servedVersion: string;
  /** The declared `ctxflow.source_version` as received, for the tooltip and the detail. */
  versionRaw: string | null;
  flag: ChunkFlag | null;
}

type CallStatus = "ok" | "failed" | "unknown";

/** One logical call: the client and server spans of a remote call are one row. */
export interface CallRow {
  id: string;
  name: string;
  status: CallStatus;
  /** Milliseconds; null when a span has no times. */
  durationMs: number | null;
  remote: boolean;
  /** Every span of the call (one, or client + server). */
  spans: ToolCallView[];
  /** The call returned items or is a retrieval span: its chunks are delivered context. */
  retrieval: boolean;
  /**
   * The call is a tool call, by the one definition of the server (`isToolCall`): kind `tool`, or a
   * retrieval with a name of its own. A native retrieval tool is both `tool` and `retrieval`; the
   * generic retrieval span and a rerank are neither tool calls.
   */
  tool: boolean;
  chunks: ChunkRow[];
  truncated: boolean;
  /** MCP server of the call; null for a tool that is no MCP call. */
  serverName: string | null;
  /** What the tool did, observed; null when no span says (an old chain). */
  access: OperationAccess | null;
  /** What the tool said it does; checked against `access`, never obeyed. */
  declaredOperation: DeclaredOperation | null;
  /** The declared operation and the observed one differ: "declared read · observed write". */
  declaredMismatch: boolean;
  /** Operations and record writes of every span of the call; the transport of an MCP call is folded in the operation. */
  activity: CallActivity;
}

/** One part of the summary line: a figure and its state colour. */
interface SummaryPart {
  text: string;
  tone: StateTone;
}

/**
 * The version label of the source now, the same label the rows use; null when no version is known
 * (a source read with no version and no series entry).
 */
export function nowVersion(l: ContextItemView["lineage"]): string | null {
  const now = l.latest;
  if (now === null) {
    return declaredVersion(l.published.version) === null &&
      l.published.versionFacts === null
      ? null
      : versionLabel(
          l.published.version,
          l.published.versionFacts,
          l.versionsLookedUp,
        );
  }
  if (declaredVersion(now.version) === null && now.versionFacts === null)
    return null;
  return versionLabel(now.version, now.versionFacts, l.versionsLookedUp);
}

/**
 * The source moved since the retrieval: the chunk is stale, the source was deleted, or its
 * version now differs from the served one (with another content hash, when both are known). The detail of a row and the lineage graph say so.
 */
export function sourceMoved(r: ChunkRow): boolean {
  const l = r.item.lineage;
  if (l.latest === null) return false;
  if (l.sourceState === "stale" || l.latest.deleted) return true;
  // The same content hash is the same source: a new version label alone is no change.
  const servedHash = r.item.declaredSource?.[DECLARED_SOURCE_HASH] || null;
  if (servedHash !== null && servedHash === l.latest.hash) return false;
  return (
    declaredVersion(l.latest.version) !== null &&
    declaredVersion(l.latest.version) !== r.versionRaw
  );
}

/** The mark of a chunk row: stale or unclear sources are marked, an unknown one says so quietly. */
function flagOf(item: ContextItemView): ChunkFlag | null {
  const l = item.lineage;
  if (l.sourceState === "stale") {
    if (l.sourceReasonCode === "source_deleted" || l.latest?.deleted === true) {
      return { tone: "attention", icon: Trash2, label: "Source deleted" };
    }
    if (l.sourceReasonCode === "chunk_deleted") {
      return { tone: "attention", icon: Trash2, label: "Chunk deleted" };
    }
    const now = nowVersion(l);
    return {
      tone: "attention",
      icon: FileClock,
      label: now === null ? "Source changed" : `Source changed · now ${now}`,
    };
  }
  if (l.sourceState === "ambiguous") {
    return { tone: "neutral", icon: Split, label: "Source unclear" };
  }
  if (l.sourceState === "unknown") {
    return {
      tone: "neutral",
      icon: CircleHelp,
      label: "Source state not known",
      iconOnly: true,
    };
  }
  return null;
}

/** The name of an item and its chunk number: a record has a name of its own and no number. */
function namesOf(item: ContextItemView): {
  document: string;
  ordinal: string | null;
  dataSource: string | null;
} {
  const sourceId = item.declaredSource?.[DECLARED_SOURCE_ID] || null;
  if (item.kind === "record") {
    const dataSource = item.declaredSource?.[DECLARED_DATA_SOURCE] || null;
    return {
      document: displayName({
        kind: "record",
        sdkTitle: item.sourceTitle,
        sourceId,
        dataSource,
      }).label,
      ordinal: null,
      dataSource,
    };
  }
  const parts = chunkParts({
    kind: "chunk",
    sdkTitle: item.sourceTitle,
    sourceId,
    chunkOrdinal: item.chunkOrdinal,
  });
  return { document: parts.document, ordinal: parts.chunk, dataSource: null };
}

/** The row of one chunk or record: its names come from `displayName`. */
function chunkRowOf(item: ContextItemView): ChunkRow {
  const names = namesOf(item);
  const declared = declaredVersion(
    item.declaredSource?.[DECLARED_SOURCE_VERSION],
  );
  const searched = item.lineage.versionsLookedUp;
  const servedHash = item.declaredSource?.[DECLARED_SOURCE_HASH] || null;
  return {
    item,
    kind: item.kind === "record" ? "record" : "chunk",
    ...names,
    version:
      declared === null ? null : versionLabel(declared, item.version, searched),
    // A served hash that was looked up and is not in the series reads like an unread version.
    servedVersion: versionLabel(
      declared ?? (searched ? servedHash : null),
      item.version,
      searched,
    ),
    versionRaw: declared,
    flag: flagOf(item),
  };
}

/** First start to last end of the spans of a call; null when no span has both times. */
function durationOf(spans: ToolCallView[]): number | null {
  const timed = spans.filter((s) => s.startedAt !== null && s.endedAt !== null);
  if (timed.length === 0) return null;
  const start = Math.min(...timed.map((s) => Date.parse(s.startedAt ?? "")));
  const end = Math.max(...timed.map((s) => Date.parse(s.endedAt ?? "")));
  return Number.isNaN(start) || Number.isNaN(end) ? null : end - start;
}

/** Failed when a tool row ended in error (a generic retrieval inside the call does not fail it); unknown when no span reports a status. */
function statusOf(spans: ToolCallView[]): CallStatus {
  const judged = spans.some((s) => s.tool)
    ? spans.filter((s) => s.tool)
    : spans;
  if (judged.some((s) => s.status === "error")) return "failed";
  return judged.some((s) => s.status !== null) ? "ok" : "unknown";
}

/** The row that names a call: tool rows before the others, a named row before an unnamed one, the server side first, then the first. */
function nameRow(spans: ToolCallView[]): ToolCallView {
  const tools = spans.some((s) => s.tool) ? spans.filter((s) => s.tool) : spans;
  const named = tools.filter((s) => s.toolName !== UNNAMED_TOOL);
  const rows = named.length > 0 ? named : tools;
  const row = rows.find((s) => s.side === "server") ?? rows[0] ?? spans[0];
  if (row === undefined) throw new Error("call without spans");
  return row;
}

/** The tool's access over the spans of its call: any write wins, then read; null when no span says. */
function accessOf(spans: ToolCallView[]): OperationAccess | null {
  const all = spans.map((s) => s.access);
  if (all.includes("write")) return "write";
  if (all.includes("read")) return "read";
  return all.includes("unknown") ? "unknown" : null;
}

/** Operations, writes and transport of every span of a call, in the order of the spans. */
function activityOf(spans: ToolCallView[]): CallActivity {
  return {
    operations: spans.flatMap((s) => s.activity.operations),
    writes: spans.flatMap((s) => s.activity.writes),
    transport: spans.flatMap((s) => s.activity.transport),
  };
}

/** The calls of a turn in order, pairs merged, with their chunk rows. */
export function callRows(turn: TurnDetail): CallRow[] {
  const groups: ToolCallView[][] = [];
  for (const c of turn.toolCalls) {
    const pair = groups.find((g) => g[0]?.callKey === c.callKey);
    if (pair) pair.push(c);
    else groups.push([c]);
  }
  return groups.flatMap((spans): CallRow[] => {
    const first = spans[0];
    if (first === undefined) return [];
    const withItems = spans.find((s) => s.contextItems.length > 0) ?? first;
    const status = statusOf(spans);
    return [
      {
        id: first.id,
        // Same pick as `bestNamed` in `go/internal/analytics/rules_turn_omissions.go`: a tool row names the call (the
        // server one first), else the server row, else the first.
        name: nameRow(spans).toolName,
        status,
        durationMs: durationOf(spans),
        // Same rule as the Tools view (`remoteCalls` in `go/internal/analytics/http_body_actions.go`): a span that says remote, or a server span.
        remote: spans.some((s) => s.remote || s.side === "server"),
        spans,
        tool: spans.some((s) => s.tool),
        retrieval:
          withItems.contextItems.length > 0 ||
          spans.some((s) => s.kind === "retrieval"),
        chunks: withItems.contextItems.map((item) => chunkRowOf(item)),
        truncated: withItems.contextItemsTruncated,
        // The server row names itself; a client row that knows no address says "Unknown server".
        serverName:
          (
            spans.find((s) => s.side === "server" && s.serverName !== null) ??
            spans.find((s) => s.serverName !== null)
          )?.serverName ?? null,
        access: accessOf(spans),
        declaredOperation:
          spans.find((s) => s.declaredOperation !== null)?.declaredOperation ??
          null,
        declaredMismatch: spans.some((s) => s.declaredMismatch),
        activity: activityOf(spans),
      },
    ];
  });
}

/** The turn has a low-confidence `no_retrieval` omission (listed, not counted). */
export function lowNoRetrieval(turn: TurnDetail): Omission | null {
  return (
    turn.omissions.find(
      (o) => o.kind === "no_retrieval" && o.confidence === "low",
    ) ?? null
  );
}

/** What the environment measures for a turn: a part it does not measure is left out of the summary. */
interface Measured {
  retrieval: boolean;
  tools: boolean;
  /** The server's `no_retrieval` omission is on this turn. */
  noRetrieval: boolean;
  /** A low-confidence `no_retrieval` is on this turn: it used tools but no retrieval (not counted, not amber). */
  noRetrievalLow: boolean;
}

/** The items of a turn with selection steps, each counted once by the server. */
function selectionParts(turn: TurnDetail, calls: CallRow[]): SummaryPart[] {
  const parts: SummaryPart[] = [
    {
      text: `${turn.retrievedItems} retrieved, ${turn.deliveredItems} delivered`,
      tone: "neutral",
    },
  ];
  // Only what was delivered: a stale chunk that a step left out never reached the answer.
  const stale = new Set(
    calls
      .flatMap((c) => c.chunks)
      .filter((c) => c.item.delivery.state === "delivered")
      .filter((c) => c.item.lineage.sourceState === "stale")
      .map(itemKeyOf),
  );
  if (stale.size > 0)
    parts.push({ text: `${stale.size} stale`, tone: "attention" });
  return parts;
}

/** The figures of the retrieval: chunks delivered and how many are stale. */
function retrievalParts(
  retrievals: CallRow[],
  measured: Measured,
): SummaryPart[] {
  if (retrievals.length === 0) {
    // Amber only on the server verdict: it leaves out agents that never retrieve and calls
    // without a server twin, so a turn with no retrieval call is not always an omission.
    if (measured.noRetrieval)
      return [{ text: "No retrieval", tone: "attention" }];
    return measured.noRetrievalLow
      ? [
          { text: "No retrieval call", tone: "neutral" },
          { text: "low confidence", tone: "neutral" },
        ]
      : [{ text: "No retrieval call", tone: "neutral" }];
  }
  const items = retrievals.flatMap((c) => c.chunks);
  const chunks = items.filter((c) => c.kind === "chunk").length;
  const records = items.length - chunks;
  const parts: SummaryPart[] = [];
  // A record is never counted as a chunk: each kind has its own figure.
  if (chunks > 0 || records === 0) {
    parts.push({
      text: `${chunks} ${chunks === 1 ? "chunk" : "chunks"}`,
      tone: "neutral",
    });
  }
  if (records > 0) {
    parts.push({
      text: `${records} ${records === 1 ? "record" : "records"}`,
      tone: "neutral",
    });
  }
  const stale = items.filter((c) => c.item.lineage.sourceState === "stale");
  if (stale.length > 0) {
    parts.push({ text: `${stale.length} stale`, tone: "attention" });
  }
  return parts;
}

/** With selection steps the items are counted once for the turn; without them, per retrieval. */
function contextParts(
  turn: TurnDetail,
  calls: CallRow[],
  measured: Measured,
): SummaryPart[] {
  const retrievals = calls.filter((c) => c.retrieval);
  const counted = turn.retrievedItems > 0 || retrievals.length > 0;
  return turn.selections.length > 0 && counted
    ? selectionParts(turn, calls)
    : retrievalParts(retrievals, measured);
}

/** "3 chunks · 3 stale · 1 tool failed": figures first, colour only where it matters. */
export function summaryOf(
  turn: TurnDetail,
  calls: CallRow[],
  measured: Measured,
): SummaryPart[] {
  const parts = measured.retrieval ? contextParts(turn, calls, measured) : [];
  const tools = calls.filter((c) => c.tool);
  const failed = tools.filter((c) => c.status === "failed").length;
  // A failed call that is no tool call (generic retrieval, rerank): its own part, as on Health.
  const failedRetrievals = calls.filter(
    (c) => !c.tool && c.status === "failed",
  ).length;
  if (failedRetrievals > 0) {
    parts.push({
      text: `${failedRetrievals} ${failedRetrievals === 1 ? "retrieval" : "retrievals"} failed`,
      tone: "failed",
    });
  }
  if (failed > 0) {
    parts.push({
      text: `${failed} ${failed === 1 ? "tool" : "tools"} failed`,
      tone: "failed",
    });
  } else if (turn.status === "error" && failedRetrievals === 0) {
    parts.push({ text: "Turn failed", tone: "failed" });
  } else if (measured.tools && tools.length > 0) {
    parts.push({
      text: `${tools.length} ${tools.length === 1 ? "tool" : "tools"}`,
      tone: "neutral",
    });
  }
  return parts;
}

/**
 * State of a turn tab: red failed tool or retrieval, amber stale or missing retrieval; null when the turn has
 * nothing to show or the kinds are not measured (never a dot from a null).
 */
export function tabTone(
  counts: OmissionCounts,
): Exclude<StateTone, "ok"> | null {
  if ((counts.tool_failed ?? 0) > 0 || (counts.retrieval_failed ?? 0) > 0) {
    return "failed";
  }
  if ((counts.stale_context ?? 0) > 0 || (counts.no_retrieval ?? 0) > 0) {
    return "attention";
  }
  return null;
}

/** Where a tool call ran: crossed a process boundary, or inside the agent. */
export const REMOTE_HINT =
  "Remote: the call crossed a process boundary (client and server spans).";
export const LOCAL_HINT =
  "Local: the tool ran inside the agent process; there is no server span.";

/** The name of a tool for people: the tool without a name is "Unnamed tool". */
export function toolLabel(toolName: string): string {
  return toolName === UNNAMED_TOOL ? "Unnamed tool" : toolName;
}

/** A call or a write is something to list under a tool or under "Outside a tool". */
export function hasActivity(a: CallActivity): boolean {
  return a.operations.length > 0 || a.writes.length > 0;
}

/** `host` or `host:port`; null without a host. */
function hostPort(host: string | null, port: number | null): string | null {
  if (host === null) return null;
  return port === null ? host : `${host}:${port}`;
}

/** The words that name a call: method, then target; empty when it has neither. */
function methodTarget(method: string | null, target: string | null): string {
  return [method, target].filter((p) => p !== null).join(" ");
}

/** Parts of the line of an HTTP call; one with nothing at all reads `HTTP`. */
function httpParts(op: OperationView, withOutcome: boolean): string[] {
  const head = methodTarget(op.method, op.target);
  const host = hostPort(op.host, op.port);
  if (head === "" && host === null) return ["HTTP"];
  const status =
    op.statusCode === null || !withOutcome ? "" : String(op.statusCode);
  return [head, host ?? "", status];
}

/**
 * The line of an operation, parts joined by ` · `: `POST /customers/1003 · api.example.com · 201 ·
 * 120 ms`, `UPDATE client.orders · postgresql · 12 ms`, `resources/read · files-mcp · file:///a.pdf`. A
 * part the span did not report is left out. `withOutcome: false` leaves out the status code and the duration.
 */
export function operationText(
  op: OperationView,
  { withOutcome = true }: { withOutcome?: boolean } = {},
): string {
  const parts: string[] = [];
  if (op.protocol === "http") {
    parts.push(...httpParts(op, withOutcome));
  } else if (op.protocol === "db") {
    const head = methodTarget(op.method, op.target);
    parts.push(head === "" ? "Database" : head, op.system ?? "");
  } else {
    parts.push(op.method ?? "MCP", op.serverName ?? "", op.target ?? "");
  }
  if (withOutcome && op.durationMs !== null)
    parts.push(formatMs(op.durationMs));
  return parts.filter((p) => p !== "").join(" · ");
}

/** The mark of an operation's access: an HTTP `write` says by method when the method decided it; a database verb is plain. */
export function accessMark(op: OperationView): string {
  return op.protocol === "http" &&
    op.access === "write" &&
    op.accessBasis === "method"
    ? "write (by method)"
    : op.access;
}

/** `8` as `v8`; a version that is no plain number stays as the writer declared it. */
export function writtenVersion(version: string | null): string | null {
  if (version === null) return null;
  return /^\d+$/.test(version) ? `v${version}` : version;
}

/** A written record: `orders · 1003 v8`; a record with no source is just its id. */
export function recordText(w: {
  source: string;
  id: string;
  version: string | null;
}): string {
  const record = w.source === "" ? w.id : `${w.source} · ${w.id}`;
  return [record, writtenVersion(w.version) ?? ""]
    .filter((p) => p !== "")
    .join(" ");
}

/** The line of a record write: `wrote orders · 1003 v8`. */
export function writeText(w: {
  source: string;
  id: string;
  version: string | null;
}): string {
  return `wrote ${recordText(w)}`;
}

/** The note of a tool that declared an operation: `declared read · observed write` when they differ. */
export function declaredText(
  declared: DeclaredOperation,
  observed: OperationAccess | null,
  mismatch: boolean,
): string {
  return mismatch && observed !== null
    ? `declared ${declared} · observed ${observed}`
    : `declared ${declared}`;
}

/** A median or p95 in milliseconds, rounded; empty when no call reported a duration. */
export function formatStat(ms: number | null): string {
  return ms === null ? "" : formatMs(Math.round(ms));
}

const TARGET_FALLBACK = { http: "HTTP", db: "Database", mcp: "MCP" } as const;

/** Parts after the method and target of a destination, by protocol: an MCP call names its server and resource. */
const TARGET_PARTS = {
  http: (head: string, t: { host: string | null }) => [head, t.host ?? ""],
  db: (head: string, t: { system?: string | null }) => [head, t.system ?? ""],
  mcp: (head: string, t: { host: string | null; target: string | null }) => [
    head,
    t.host ?? "",
    t.target ?? "",
  ],
} as const;

/**
 * The destination of a group of calls (Tools, App calls): `POST /customers/{id} · api.example.com`,
 * `UPDATE client.orders · postgresql`, `resources/read · files-mcp · file:///a.pdf`. A part the
 * calls did not report is left out. The caller marks a derived template.
 */
export function targetText(t: {
  protocol: "http" | "db" | "mcp";
  method?: string | null;
  host: string | null;
  system?: string | null;
  target: string | null;
}): string {
  const head = methodTarget(
    t.method ?? null,
    t.protocol === "mcp" ? null : t.target,
  );
  const parts = TARGET_PARTS[t.protocol](head, t);
  const text = parts.filter((p) => p !== "").join(" · ");
  return text === "" ? TARGET_FALLBACK[t.protocol] : text;
}

/** The span ref of the call that holds the items of a row: the span that returned them, else the first. */
export function callSpanRef(row: CallRow): string | null {
  return (
    (row.spans.find((s) => s.contextItems.length > 0) ?? row.spans[0])
      ?.spanRef ?? null
  );
}

/** What the turn says where retrieval is not measured. */
export const RETRIEVAL_NOT_MEASURED =
  "Retrieval is not measured here. It needs the retrieval spans of the agent.";

/** What two items match by. */
function itemKeyOf(r: ChunkRow): string {
  return `${r.item.kind}:${r.item.ref}`;
}

/** Rows of one call, so their texts and chain are those of that call; no call: only a step named them. */
interface RowGroup {
  call: CallRow | null;
  rows: ChunkRow[];
}

/** One stop of the trail: a search, a selection step or what was delivered. */
interface TrailStop {
  id: string;
  /** "8", "−5", "Failed" or "Not known". */
  figure: string;
  label: string;
  /** The figure in words, for screen readers. */
  spoken: string;
  failed: boolean;
}

/** One selection step: what it left out and what is known about it. */
export interface SelectionGroup {
  id: string;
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
  parts: RowGroup[];
}

/** The retrieval of a turn with selection steps. */
export interface SelectionTrail {
  /** "2 of 8 retrieved chunks". */
  heading: string;
  /** "Some chunks may not have reached the reranker"; empty when all origins are known. */
  warnings: string[];
  searches: TrailStop[];
  steps: TrailStop[];
  delivered: TrailStop;
  /** What was delivered, each item once. */
  kept: RowGroup[];
  /** The steps, the last one first: the nearest to what was delivered. */
  groups: SelectionGroup[];
}

/** "chunk", "record" or, for a mix of both, "item". */
function nounOf(rows: readonly ChunkRow[], count: number): string {
  const kinds = new Set(rows.map((r) => r.kind));
  const noun = kinds.size > 1 ? "item" : (rows[0]?.kind ?? "chunk");
  return count === 1 ? noun : `${noun}s`;
}

/** "a", "a and b", "a, b and c". */
function listed(names: readonly string[]): string {
  if (names.length < 2) return names.join("");
  return `${names.slice(0, -1).join(", ")} and ${names.at(-1) ?? ""}`;
}

/** Rows put together by the call they come from, in order of first appearance. */
function groupByCall(rows: readonly [CallRow | null, ChunkRow][]): RowGroup[] {
  const groups = new Map<CallRow | null, ChunkRow[]>();
  for (const [call, row] of rows) {
    const held = groups.get(call);
    if (held) held.push(row);
    else groups.set(call, [row]);
  }
  return [...groups].map(([call, list]) => ({ call, rows: list }));
}

/** What the trail reads of the turn: every item once, with the call that describes it. */
interface TrailContext {
  /** Searches first: an item is described by the retrieval that found it. */
  calls: CallRow[];
  items: Map<string, [CallRow, ChunkRow]>;
  /** The call of each span, to name an earlier result and to know what a step kept. */
  bySpan: Map<string, CallRow>;
  names: Map<string, string>;
}

function trailContext(turn: TurnDetail, searches: CallRow[], all: CallRow[]) {
  const calls = [...searches, ...all.filter((c) => !searches.includes(c))];
  const items = new Map<string, [CallRow, ChunkRow]>();
  for (const call of calls) {
    for (const row of call.chunks) {
      if (!items.has(itemKeyOf(row))) items.set(itemKeyOf(row), [call, row]);
    }
  }
  const bySpan = new Map(
    all.flatMap((c) => c.spans.map((s) => [s.id, c] as const)),
  );
  const names = new Map([
    // A search with no name is left out: the sentence then says "an earlier result".
    ...[...bySpan]
      .filter(([, c]) => c.name !== UNNAMED_TOOL)
      .map(([id, c]) => [id, c.name] as const),
    ...turn.selections.map((s) => [s.id, s.name] as const),
  ]);
  return { calls, items, bySpan, names } satisfies TrailContext;
}

/**
 * A step that did not say what it received, about the earlier results it may not have had: what
 * it says of them is only what the rows show.
 */
function unsureNote(step: Selection, context: TrailContext): string | null {
  if (step.unsureOrigins.length === 0) return null;
  const names = [
    ...new Set(
      step.unsureOrigins.map(
        (id) => context.names.get(id) ?? "an earlier result",
      ),
    ),
  ];
  if (step.unsureOriginsTruncated) names.push("other results");
  const origins = step.unsureOrigins.flatMap(
    (id) => context.bySpan.get(id)?.chunks ?? [],
  );
  const kept = new Set(
    context.bySpan.get(step.id)?.chunks.map(itemKeyOf) ?? [],
  );
  const first = origins.some((r) => kept.has(itemKeyOf(r)))
    ? `${step.name} did not say what it received, so it is not known whether the chunks of ${listed(names)} reached it.`
    : `${step.name} kept no chunk from ${listed(names)} and did not say what it received.`;
  const allDelivered = origins.every(
    (r) => r.item.delivery.state === "delivered",
  );
  return allDelivered ? `${first} They are listed as delivered.` : first;
}

/** The sentence of a step that lists nothing. */
function emptyNote(step: Selection, failed: boolean): string {
  if (failed) return `${step.name} failed and left nothing out.`;
  if (step.basis !== "unknown") return `${step.name} left nothing out.`;
  return step.received === null
    ? `${step.name} does not report what it received, so nothing is counted as left out.`
    : `${step.name} did not report what it kept, so nothing is counted as left out.`;
}

function selectionGroup(
  step: Selection,
  context: TrailContext,
): SelectionGroup {
  const failed = step.status === "error";
  const rows = step.discarded.map(
    (item): [CallRow | null, ChunkRow] =>
      context.items.get(`${item.kind}:${item.ref}`) ?? [null, chunkRowOf(item)],
  );
  const count = rows.length;
  const noun = nounOf(
    rows.map(([, r]) => r),
    count,
  );
  const countText = `${count} ${noun}`;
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
    status: failed ? "failed" : "ok",
    basis: step.basis,
    title,
    detail: count > 0 ? `${total}${reason}` : null,
    note: note === null ? null : `${note}${why}`,
    count,
    countText,
    truncated: step.discardedTruncated,
    parts: groupByCall(rows),
  };
}

function stepStop(group: SelectionGroup, name: string): TrailStop {
  const stop = { id: group.id, label: name, failed: group.status === "failed" };
  if (stop.failed) return { ...stop, figure: "Failed", spoken: "failed" };
  if (group.basis === "unknown")
    return {
      ...stop,
      figure: "Not known",
      spoken: "what it left out is not known",
    };
  const plus = group.truncated ? "+" : "";
  const least = group.truncated ? "at least " : "";
  return {
    ...stop,
    figure: `−${group.count}${plus}`,
    spoken: `left out ${least}${group.count}`,
  };
}

/** The searches of the trail; items that only a step named get a stop of their own. */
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
  const seen = new Set(searches.flatMap((c) => c.chunks.map(itemKeyOf)));
  const others = turn.retrievedItems - seen.size;
  if (others > 0 && !searches.some((c) => c.truncated)) {
    stops.push({
      id: "unrecorded",
      figure: String(others),
      label: "Retrieved, no search recorded",
      spoken: `${others} retrieved`,
      failed: false,
    });
  }
  return stops;
}

/**
 * The calls as the chips of a turn list them: a selection step names only the items no other call
 * returned, so an item is not listed again by each step that passed it on.
 */
export function chipCalls(turn: TurnDetail, calls: CallRow[]): CallRow[] {
  const stepIds = new Set(turn.selections.map((s) => s.id));
  const isStep = (c: CallRow) => c.spans.some((s) => stepIds.has(s.id));
  const returned = new Set(
    calls.filter((c) => !isStep(c)).flatMap((c) => c.chunks.map(itemKeyOf)),
  );
  return calls.map((c) =>
    isStep(c)
      ? { ...c, chunks: c.chunks.filter((r) => !returned.has(itemKeyOf(r))) }
      : c,
  );
}

/** The trail of a turn with selection steps; null for a turn without them, which reads as before. */
export function selectionTrail(
  turn: TurnDetail,
  calls: CallRow[],
): SelectionTrail | null {
  if (turn.selections.length === 0) return null;
  const stepIds = new Set(turn.selections.map((s) => s.id));
  const searches = calls.filter(
    (c) => c.retrieval && !c.spans.some((s) => stepIds.has(s.id)),
  );
  const context = trailContext(turn, searches, calls);
  // As the server counts: of what no search returned, only a step that declared its input counts.
  const uncounted = new Set(
    turn.selections.filter((s) => s.basis !== "declared").map((s) => s.id),
  );
  const kept = [...context.items.values()].filter(
    ([call, r]) =>
      r.item.delivery.state === "delivered" &&
      !call.spans.some((s) => uncounted.has(s.id)),
  );
  const groups = turn.selections.map((s) => selectionGroup(s, context));
  const rows = [
    ...kept.map(([, r]) => r),
    ...groups.flatMap((g) => g.parts.flatMap((p) => p.rows)),
  ];
  const { retrievedItems: retrieved, deliveredItems: delivered } = turn;
  return {
    heading:
      retrieved === delivered
        ? `${delivered} ${nounOf(rows, delivered)}`
        : `${delivered} of ${retrieved} retrieved ${nounOf(rows, retrieved)}`,
    warnings: turn.selections
      .filter((s) => s.status !== "error" && s.unsureOrigins.length > 0)
      .map((s) => `Some chunks may not have reached ${s.name}`),
    searches: searchStops(turn, searches),
    steps: turn.selections.flatMap((s, i) => {
      const group = groups[i];
      return group === undefined ? [] : [stepStop(group, s.name)];
    }),
    delivered: {
      id: "delivered",
      figure: String(delivered),
      label: "Delivered",
      spoken: `${delivered} delivered`,
      failed: false,
    },
    kept: groupByCall(kept),
    groups: groups.toReversed(),
  };
}
