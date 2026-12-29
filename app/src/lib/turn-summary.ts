/** The one-line summary of a turn and the state of its tab. */
import type {
  AnalyticsTurnDetailBody as TurnDetail,
  AnalyticsOmissionBody as Omission,
  AnalyticsOmissionCounts as OmissionCounts,
} from "@/generated/api/types.gen";
import { plural } from "@/lib/format";
import type { StateTone } from "@/lib/state-tone";
import { type CallRow, capitalized, nounOf } from "@/lib/turn-rows";
import { itemRows, searchRows, uncountedItems } from "@/lib/selection-trail";

/** One part of the summary line: a figure and its state colour. */
interface SummaryPart {
  text: string;
  tone: StateTone;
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

/**
 * The items of a turn with selection steps: the figures and the delivered list are the server's.
 * `searched`: a search is recorded, so an incomplete number retrieved is still a lower bound.
 */
function selectionParts(turn: TurnDetail, searched: boolean): SummaryPart[] {
  const delivered = `${turn.deliveredItems} delivered`;
  const retrieved = `${turn.retrievedItems} retrieved, ${delivered}`;
  let text = `${delivered}, number retrieved not known`;
  if (turn.retrievedComplete) text = retrieved;
  else if (searched && turn.retrievedItems > 0) text = `at least ${retrieved}`;
  const parts: SummaryPart[] = [{ text, tone: "neutral" }];
  // Only what was delivered: a stale chunk that a step left out never reached the answer.
  const stale = turn.delivered.filter(
    (i) => i.lineage.sourceState === "stale",
  ).length;
  if (stale > 0) {
    const least = turn.deliveredTruncated ? "at least " : "";
    parts.push({ text: `${least}${stale} stale`, tone: "attention" });
  }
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
    parts.push({ text: plural(chunks, "chunk"), tone: "neutral" });
  }
  if (records > 0) {
    parts.push({ text: plural(records, "record"), tone: "neutral" });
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
  if (turn.selections.length === 0) {
    return retrievalParts(
      calls.filter((c) => c.retrieval),
      measured,
    );
  }
  const rows = itemRows(turn, calls);
  const searches = searchRows(turn, rows);
  // Only items that nothing can count: no figure to give, and not "no retrieval" either.
  const uncounted = uncountedItems(turn, rows);
  if (turn.retrievedItems === 0 && uncounted.length > 0) {
    const noun = capitalized(nounOf(uncounted, 2));
    return [{ text: `${noun} cannot be counted`, tone: "neutral" }];
  }
  // Steps that held nothing and no search: the turn reads as one with no retrieval.
  return turn.retrievedItems > 0 || searches.length > 0
    ? selectionParts(turn, searches.length > 0)
    : retrievalParts(searches, measured);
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
      text: `${plural(failedRetrievals, "retrieval")} failed`,
      tone: "failed",
    });
  }
  if (failed > 0) {
    parts.push({
      text: `${plural(failed, "tool")} failed`,
      tone: "failed",
    });
  } else if (turn.status === "error" && failedRetrievals === 0) {
    parts.push({ text: "Turn failed", tone: "failed" });
  } else if (measured.tools && tools.length > 0) {
    parts.push({ text: plural(tools.length, "tool"), tone: "neutral" });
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

/** What the turn says where retrieval is not measured. */
export const RETRIEVAL_NOT_MEASURED =
  "Retrieval is not measured here. It needs the retrieval spans of the agent.";
