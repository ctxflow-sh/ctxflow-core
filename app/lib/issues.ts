/**
 * Issues: the people-facing name of each omission kind, and the value of the `?issue=` filter of
 * Conversations (the API takes the kind). One spec per kind, in display order.
 */
import type { Component } from "vue";
import { CircleDashed, FileClock, SearchX, WrenchOff } from "@lucide/vue";
import type { OmissionKind } from "#shared/omissions";
import type { StateTone } from "@/lib/state-tone";

/** URL value of the Issues filter (`?issue=stale`); the API takes the omission kind. */
export const ISSUE_SLUGS = [
  "stale",
  "missing-retrieval",
  "failed-tool",
  "unused",
] as const;
export type IssueSlug = (typeof ISSUE_SLUGS)[number];

export interface IssueSpec {
  slug: IssueSlug;
  kind: OmissionKind;
  /** Chip and row name: 2-3 plain words, never a code. */
  label: string;
  icon: Component;
  tone: Exclude<StateTone, "ok">;
  /** False for "Unused context": shown, never counted as an issue nor badged by default. */
  actionable: boolean;
  /** One sentence for the (i) popover. */
  info: string;
  /** What the environment must report to measure it, in plain words (no signal codes). */
  needs: string;
}

export const ISSUES: Record<IssueSlug, IssueSpec> = {
  stale: {
    slug: "stale",
    kind: "stale_context",
    label: "Stale context",
    icon: FileClock,
    tone: "attention",
    actionable: true,
    info: "The agent got a chunk whose source had changed or was deleted when it was retrieved.",
    needs: "source reads from the ingestion",
  },
  "missing-retrieval": {
    slug: "missing-retrieval",
    kind: "no_retrieval",
    label: "Missing retrieval",
    icon: SearchX,
    tone: "attention",
    actionable: true,
    info: "The agent answered a turn without retrieving any context.",
    needs: "retrieval and tool spans",
  },
  "failed-tool": {
    slug: "failed-tool",
    kind: "tool_failed",
    label: "Failed tool",
    icon: WrenchOff,
    tone: "failed",
    actionable: true,
    info: "A tool call of the turn ended with an error.",
    needs: "tool spans",
  },
  unused: {
    slug: "unused",
    kind: "context_ignored",
    label: "Unused context",
    icon: CircleDashed,
    tone: "neutral",
    actionable: false,
    info: "Retrieved text with no overlap in the answer. A hint, not proof that the agent ignored it.",
    needs: "usage scoring of the answers",
  },
};

/** Issue specs in display order. */
export const ISSUE_LIST: IssueSpec[] = ISSUE_SLUGS.map((s) => ISSUES[s]);

/** The slug of a `?issue=` value; null when absent or unknown (an unknown value is ignored). */
export function issueSlugOf(value: unknown): IssueSlug | null {
  return ISSUE_SLUGS.find((s) => s === value) ?? null;
}
