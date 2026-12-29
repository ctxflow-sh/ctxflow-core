/**
 * The rows of a turn: its calls, client and server spans merged, with one row per chunk or record
 * they returned; the key of an item and the noun for a set of them. Pure functions over the read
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
  AnalyticsCallActivityBody as CallActivity,
  AnalyticsContextItemBody as ContextItemView,
} from "@/generated/api/types.gen";
import type { StateTone } from "@/lib/state-tone";
import { chunkParts, displayName } from "#shared/display-name";
import { declaredVersion } from "#shared/version-key";
import { versionLabel } from "@/lib/format";
import type { DeclaredOperation, OperationAccess } from "@/lib/operation-text";

/** Walkable back to its origin: not with no id or text hash, nor a resource (it has no artifact). */
export function inChain(item: { ref: string; kind: string }): boolean {
  return !isUnidentified(item) && item.kind !== "resource";
}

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
export function chunkRowOf(item: ContextItemView): ChunkRow {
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
export function durationOf(spans: ToolCallView[]): number | null {
  const timed = spans.filter((s) => s.startedAt !== null && s.endedAt !== null);
  if (timed.length === 0) return null;
  const start = Math.min(...timed.map((s) => Date.parse(s.startedAt ?? "")));
  const end = Math.max(...timed.map((s) => Date.parse(s.endedAt ?? "")));
  return Number.isNaN(start) || Number.isNaN(end) ? null : end - start;
}

/** Failed when a tool row ended in error (a generic retrieval inside the call does not fail it); unknown when no span reports a status. */
export function statusOf(spans: ToolCallView[]): CallStatus {
  const judged = spans.some((s) => s.tool)
    ? spans.filter((s) => s.tool)
    : spans;
  if (judged.some((s) => s.status === "error")) return "failed";
  return judged.some((s) => s.status !== null) ? "ok" : "unknown";
}

/** The row that names a call: tool rows before the others, a named row before an unnamed one, the server side first, then the first. */
export function nameRow(spans: ToolCallView[]): ToolCallView {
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

/** Whether a span returned items or is a retrieval span: its items are context. */
export function holdsItems(s: ToolCallView): boolean {
  return s.contextItems.length > 0 || s.kind === "retrieval";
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
        retrieval: spans.some(holdsItems),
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

/** The span ref of the call that holds the items of a row: the span that returned them, else the first. */
export function callSpanRef(row: CallRow): string | null {
  return (
    (row.spans.find((s) => s.contextItems.length > 0) ?? row.spans[0])
      ?.spanRef ?? null
  );
}

/** An item with neither an id nor a text hash: it matches nothing and the server does not count it. */
export function isUnidentified(item: { ref: string }): boolean {
  return item.ref.startsWith("unverifiable:");
}

/** What two items match by: a chunk and a record can have the same ref. */
export function itemKeyOf(item: { kind: string; ref: string }): string {
  return `${item.kind}:${item.ref}`;
}

/** "chunk", "record" or, for a mix of both, "item". */
export function nounOf(
  items: readonly { kind: string }[],
  count: number,
): string {
  const records = items.filter((i) => i.kind === "record").length;
  let noun = records === 0 ? "chunk" : "item";
  if (records > 0 && records === items.length) noun = "record";
  return count === 1 ? noun : `${noun}s`;
}

/** `word` with its first letter in upper case. */
export function capitalized(word: string): string {
  return `${word.charAt(0).toUpperCase()}${word.slice(1)}`;
}
