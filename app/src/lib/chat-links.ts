/** Where the things a chat names are shown: only the pages that have the thing to show are linked. */
import type { RouteLocationRaw } from "vue-router";
import { MAX_WINDOW_MS } from "#shared/call-operations";
import { rangeQueryFor } from "@/lib/range";
import type { SignalId } from "#shared/capabilities";
import {
  recordTo,
  traceTo,
  turnDetailTo,
  type PathOf,
} from "@/lib/trace-links";
import { inChain } from "@/lib/turn-view";
import type {
  AnalyticsChatChunk,
  AnalyticsChatToolCall,
  AnalyticsChatTurn,
} from "@/generated/api/types.gen";

export interface ChatLink {
  id: string;
  label: string;
  to: RouteLocationRaw;
}

/** One thing said of a conversation; a link when it has a place to go. */
export interface ChatAbout {
  id: string;
  text: string;
  to?: RouteLocationRaw;
  /** What the link is, for those who do not see its place. */
  name?: string;
}

/** What the links of a chat depend on. */
export interface ChatLinkContext {
  pathOf: PathOf;
  /** The environment measures these signals: a page without them shows nothing. */
  has: (needs: readonly SignalId[]) => boolean;
  conversationRef: string | null;
  /** The scores of others are still hidden: the trace explorer shows them, so it is not linked. */
  blind: boolean;
}

const detail = (
  context: ChatLinkContext,
  turn: AnalyticsChatTurn,
  item?: { call: string; rank: number },
) =>
  turnDetailTo(
    context.pathOf,
    { turnRef: turn.turnRef, conversationRef: context.conversationRef },
    item,
  );

/** The id of a record inside its data source, as the record page takes it; null when the two do not agree. */
function recordOf(
  chunk: AnalyticsChatChunk,
): { source: string; id: string } | null {
  const { sourceId, dataSource, itemRef } = chunk;
  // The record page finds a read by the stored item id: it must be the declared one.
  if (sourceId === null || sourceId !== itemRef) return null;
  if (dataSource === null) return { source: "", id: sourceId };
  const prefix = `${dataSource}/`;
  return sourceId.startsWith(prefix) && sourceId.length > prefix.length
    ? { source: dataSource, id: sourceId.slice(prefix.length) }
    : null;
}

/** A retrieved chunk: its document or record, where it came from and the call that retrieved it. */
export function chunkLinks(
  context: ChatLinkContext,
  turn: AnalyticsChatTurn,
  chunk: AnalyticsChatChunk,
): ChatLink[] {
  const links: ChatLink[] = [];
  if (
    chunk.kind === "chunk" &&
    chunk.sourceId !== null &&
    context.has(["retrieval-ids"])
  )
    links.push({
      id: "document",
      label: "Open its document",
      to: {
        path: context.pathOf("documents"),
        query: { doc: chunk.sourceId, ...rangeQueryFor(chunk.receivedAt) },
      },
    });
  const record = chunk.kind === "record" ? recordOf(chunk) : null;
  if (record !== null)
    links.push({
      id: "record",
      label: "Open its record",
      to: recordTo(context.pathOf, record),
    });
  if (inChain({ ref: chunk.itemRef, kind: chunk.kind }))
    links.push({
      id: "provenance",
      label: "See where it came from",
      to: detail(context, turn, { call: chunk.spanRef, rank: chunk.rank }),
    });
  if (!context.blind)
    links.push({
      id: "trace",
      label: "Retrieval call in the trace",
      to: traceTo(context.pathOf, turn.traceRef, chunk.spanRef),
    });
  return links;
}

/** A tool call: its span and the figures of its tool. */
export function toolLinks(
  context: ChatLinkContext,
  turn: AnalyticsChatTurn,
  call: AnalyticsChatToolCall,
): ChatLink[] {
  const links: ChatLink[] = [];
  if (!context.blind)
    links.push({
      id: "trace",
      label: "This call in the trace",
      to: traceTo(context.pathOf, turn.traceRef, call.spanRef),
    });
  // The Tools page shows nothing without end users and tool calls.
  if (call.inTools && context.has(["identity", "tools"]))
    links.push({
      id: "tool",
      label: "This tool in Tools",
      to: {
        path: context.pathOf("tools"),
        query: {
          tool: call.name,
          ...rangeQueryFor(call.receivedAt, MAX_WINDOW_MS),
        },
      },
    });
  return links;
}

/** An answer: its turn in Detail and its trace. */
export function answerLinks(
  context: ChatLinkContext,
  turn: AnalyticsChatTurn,
): ChatLink[] {
  const links: ChatLink[] = [
    { id: "detail", label: "This turn in Detail", to: detail(context, turn) },
  ];
  if (!context.blind)
    links.push({
      id: "trace",
      label: "Trace of this turn",
      to: traceTo(context.pathOf, turn.traceRef),
    });
  return links;
}

/** The conversations of an end user, of an agent or of a prompt version, active in a range that holds `at`. */
export function conversationsTo(
  context: Pick<ChatLinkContext, "pathOf">,
  filter:
    | { user: string }
    | { agent: string }
    | { prompt: string; promptVersion: string },
  at: string | null,
): RouteLocationRaw {
  return {
    path: context.pathOf("conversations"),
    query: { ...filter, dateMode: "active", ...rangeQueryFor(at) },
  };
}
