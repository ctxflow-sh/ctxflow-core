/**
 * View model of the phase 2 turn (M2/M3): a turn becomes call groups with one row per chunk,
 * one row per tool call, a one-line summary and the state of each tab. Pure functions over the
 * read contracts; on implementation they move to `app/lib/turn-view.ts`.
 */
import type { Component } from "vue";
import { FileClock, Split, Trash2 } from "@lucide/vue";
import {
  DECLARED_SOURCE_ID,
  DECLARED_SOURCE_VERSION,
  type ContextItemView,
  type ItemUsage,
} from "#shared/agent-read";
import type { OmissionCounts, StateTone } from "@/design/ux-p1";
import type { ToolCallTimed, TurnView } from "@/design/ux-p2";

/** The one state mark a chunk row can carry; null when the source is current or unknown. */
export interface ChunkFlag {
  tone: StateTone;
  icon: Component;
  /** 2-4 words: "Source changed · now v2". */
  label: string;
}

export interface ChunkRow {
  item: ContextItemView;
  /** `ctxflow.source_id`, the document people know; null when the retriever declared none. */
  document: string | null;
  version: string | null;
  /** Verdict; null when not scored or usage is not measured (then the row shows nothing). */
  usage: ItemUsage | null;
  flag: ChunkFlag | null;
}

export type CallStatus = "ok" | "failed" | "unknown";

/** One logical call: the client and server spans of a remote call are one row. */
export interface CallRow {
  id: number;
  name: string;
  status: CallStatus;
  /** Milliseconds; null when a span has no times. */
  durationMs: number | null;
  remote: boolean;
  /** Every span of the call (one, or client + server). */
  spans: ToolCallTimed[];
  /** Status message of the failed side. */
  message: string | null;
  retrieval: boolean;
  chunks: ChunkRow[];
  truncated: boolean;
}

/** One part of the summary line: a figure and its state colour. */
export interface SummaryPart {
  text: string;
  tone: StateTone;
}

function flagOf(item: ContextItemView): ChunkFlag | null {
  const l = item.lineage;
  if (l.sourceState === "stale") {
    if (l.sourceReasonCode === "source_deleted" || l.latest?.deleted === true) {
      return { tone: "attention", icon: Trash2, label: "Source deleted" };
    }
    const now = l.latest?.version ?? l.published.version;
    return {
      tone: "attention",
      icon: FileClock,
      label: now === null ? "Source changed" : `Source changed · now ${now}`,
    };
  }
  if (l.sourceState === "ambiguous") {
    return { tone: "neutral", icon: Split, label: "Source unclear" };
  }
  return null;
}

function durationOf(spans: ToolCallTimed[]): number | null {
  const outer = spans[0];
  if (outer?.startedAt == null || outer.endedAt == null) return null;
  return Date.parse(outer.endedAt) - Date.parse(outer.startedAt);
}

/** The calls of a turn in order, pairs merged, with their chunk rows. */
export function callRows(turn: TurnView): CallRow[] {
  const groups: ToolCallTimed[][] = [];
  for (const c of turn.toolCalls) {
    const pair =
      c.pairId === null
        ? undefined
        : groups.find((g) => g[0]?.pairId === c.pairId);
    if (pair) pair.push(c);
    else groups.push([c]);
  }
  const verdicts = turn.usage?.items ?? [];
  return groups.flatMap((spans) => {
    const first = spans[0];
    if (first === undefined) return [];
    const withItems = spans.find((s) => s.contextItems.length > 0) ?? first;
    const failed = spans.find((s) => s.status === "error");
    const known = spans.some((s) => s.status !== null);
    return [
      {
        id: first.id,
        name: first.toolName,
        status: failed ? "failed" : known ? "ok" : "unknown",
        durationMs: durationOf(spans),
        remote: first.pairId !== null,
        spans,
        message: failed?.statusMessage ?? null,
        retrieval:
          withItems.contextItems.length > 0 ||
          spans.some((s) => s.kind === "retrieval"),
        chunks: withItems.contextItems.map((item) => ({
          item,
          document: item.declaredC1?.[DECLARED_SOURCE_ID] || null,
          version: item.declaredC1?.[DECLARED_SOURCE_VERSION] || null,
          usage: verdicts.find((v) => v.ref === item.ref) ?? null,
          flag: flagOf(item),
        })),
        truncated: withItems.contextItemsTruncated,
      },
    ];
  });
}

/** "3 chunks · 0 used · 3 stale · 1 tool failed": figures first, colour only where it matters. */
export function summaryOf(turn: TurnView, calls: CallRow[]): SummaryPart[] {
  const retrievals = calls.filter((c) => c.retrieval);
  const tools = calls.filter((c) => !c.retrieval);
  const chunks = retrievals.flatMap((c) => c.chunks);
  const parts: SummaryPart[] = [];
  if (retrievals.length === 0) {
    parts.push({ text: "No retrieval", tone: "attention" });
  } else {
    parts.push({
      text: `${chunks.length} ${chunks.length === 1 ? "chunk" : "chunks"}`,
      tone: "neutral",
    });
    const scored = chunks.filter((c) => c.usage !== null);
    if (scored.length > 0) {
      parts.push({
        text: `${scored.filter((c) => c.usage?.used === true).length} used`,
        tone: "neutral",
      });
    }
    const stale = chunks.filter((c) => c.item.lineage.sourceState === "stale");
    if (stale.length > 0) {
      parts.push({ text: `${stale.length} stale`, tone: "attention" });
    }
  }
  const failed = calls.filter((c) => c.status === "failed").length;
  if (failed > 0) {
    parts.push({
      text: `${failed} ${failed === 1 ? "tool" : "tools"} failed`,
      tone: "failed",
    });
  } else if (turn.status === "error") {
    parts.push({ text: "Turn failed", tone: "failed" });
  } else if (tools.length > 0) {
    parts.push({
      text: `${tools.length} ${tools.length === 1 ? "tool" : "tools"}`,
      tone: "neutral",
    });
  }
  return parts;
}

/**
 * State of a turn tab: red failed tool, amber stale or missing retrieval, grey unused context
 * only; null when the turn has nothing to show.
 */
export function tabTone(
  counts: OmissionCounts,
): Exclude<StateTone, "ok"> | null {
  if ((counts.tool_failed ?? 0) > 0) return "failed";
  if ((counts.stale_context ?? 0) > 0 || (counts.no_retrieval ?? 0) > 0) {
    return "attention";
  }
  if ((counts.context_ignored ?? 0) > 0) return "neutral";
  return null;
}

/** Sum of the omissions of every turn, for the conversation header icons. */
export function sumCounts(list: OmissionCounts[]): OmissionCounts {
  const add = (k: keyof OmissionCounts): number =>
    list.reduce((n, c) => n + (c[k] ?? 0), 0);
  return {
    stale_context: add("stale_context"),
    no_retrieval: add("no_retrieval"),
    tool_failed: add("tool_failed"),
    context_ignored: add("context_ignored"),
  };
}

/** `420 ms`, `2.1 s`. */
export function formatMs(ms: number): string {
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)} s` : `${ms} ms`;
}
