/** Judges and their runs: the people-facing words for statuses, reasons, prompt codes and providers. */
import type { EvalsSettingsTab } from "@/lib/evals";
import { VALUE_TYPE_LABELS } from "@/lib/scores";
import type {
  EvalsPromptVersionBody,
  EvalsEvaluatorBody,
  EvalsReasonCountBody,
  EvalsRunBody,
  LlmconnectionsConnectionBody,
} from "@/generated/api/types.gen";

type RunStatus = EvalsRunBody["status"];

export const RUN_STATUS_LABELS: Record<RunStatus, string> = {
  queued: "Queued",
  running: "Running",
  completed: "Done",
  cancelled: "Stopped",
  failed: "Failed",
};

/** True while a run can still change: the page reads it again. */
export function isLive(run: Pick<EvalsRunBody, "status">): boolean {
  return run.status === "queued" || run.status === "running";
}

/** How often a run on its way is read again. */
export const RUN_POLL_MS = 2000;

/**
 * How long after a stop the calls already sent can still end and add scores: longer than the server gives a step of
 * calls.
 */
export const SETTLE_MS = 110_000;

/** True while the numbers of a stopped run can still grow. */
export function isSettling(
  run: Pick<EvalsRunBody, "status" | "finishedAt">,
  now: number,
): boolean {
  return (
    run.status === "cancelled" &&
    run.finishedAt !== null &&
    now - Date.parse(run.finishedAt) < SETTLE_MS
  );
}

/** Which version numbers of a judge are the ctxflow prompt, in words; empty when none is. */
export function ctxflowVersionsNote(
  versions: readonly Pick<EvalsPromptVersionBody, "source" | "version">[],
): string {
  const numbers = versions
    .filter((v) => v.source === "ctxflow")
    .map((v) => String(v.version))
    .sort((a, b) => Number(a) - Number(b));
  if (numbers.length === 0) return "";
  const which =
    numbers.length === 1
      ? `Version ${listed(numbers)} is`
      : `Versions ${listed(numbers)} are`;
  return `${which} the ctxflow prompt, kept when a run used it.`;
}

/** The reasons of a run, those that read the same added up in one row. */
export function reasonRows(
  reasons: readonly EvalsReasonCountBody[],
): EvalsReasonCountBody[] {
  const rows = new Map<string, EvalsReasonCountBody>();
  for (const r of reasons) {
    const key = `${r.status}:${reasonText(r.reason)}`;
    const row = rows.get(key);
    rows.set(
      key,
      row === undefined ? { ...r } : { ...row, count: row.count + r.count },
    );
  }
  return [...rows.values()];
}

/** Why a turn was skipped or failed. */
const REASONS: Record<string, string> = {
  text_expired: "The stored text of the turn has expired",
  text_not_stored: "The text of the turn was not stored",
  text_cut: "Part of the text of this turn was cut",
  no_text: "The question or the answer of this turn has no text",
  no_question: "The question or the answer of this turn is not known",
  no_context: "No context reached the model, and the prompt needs it",
  turn_not_found: "The turn is no longer there",
  erasure_pending: "The end user of the turn asked to be erased",
  invalid_answer: "The model did not answer in the expected form",
  model_refused: "The model refused to judge the turn",
  provider_refused: "The provider refused the request",
  rate_limited: "The provider was limiting requests",
  timeout: "The model did not answer in time",
  unavailable: "The provider was not available",
  interrupted: "The work on the turn was interrupted",
  score_refused: "The score could not be saved",
};

/** Why a whole run stopped, what to do about it and the tab of the evals settings where that is done, if it is there. */
const STOPS: Record<
  string,
  { reason: string; action: string; tab?: EvalsSettingsTab }
> = {
  key_rejected: {
    tab: "model-connections",
    reason: "The provider rejected the key of the connection",
    action:
      "Replace the key of the connection in Evals settings, then run again.",
  },
  needs_new_key: {
    tab: "model-connections",
    reason: "The stored key of the connection cannot be opened any more",
    action:
      "Replace the key of the connection in Evals settings, then run again.",
  },
  model_not_found: {
    tab: "model-connections",
    reason: "The provider did not find the model or the address",
    action:
      "Check the model name. For a compatible server, check also that the base URL of the connection has its version path, such as /v1. Then run again.",
  },
  address_refused: {
    tab: "model-connections",
    reason: "The server does not allow the address of the connection",
    action:
      "Use a connection with another base URL, or ask who runs the server to allow this one.",
  },
  connection_deleted: {
    tab: "model-connections",
    reason: "The model connection was deleted",
    action: "Run again with another connection.",
  },
  text_storage_off: {
    reason: "The project does not store text any more",
    action:
      "A judge reads stored text. Turn text storage on in the project, then run again.",
  },
  field_archived: {
    tab: "fields",
    reason: "The field this judge fills was removed",
    action: "Restore the field in Evals settings, then run again.",
  },
  model_timeout: {
    tab: "model-connections",
    reason: "The model did not answer in time",
    action:
      "Use a faster model, or check the server of the connection, then run again.",
  },
  preparation_failed: {
    reason: "ctxflow could not read the next turns of the run",
    action: "Run again. If it happens again, ask who runs the server.",
  },
};

/** A reason of a turn or a run in plain words; an unknown one as the server wrote it. */
export function reasonText(reason: string): string {
  return REASONS[reason] ?? STOPS[reason]?.reason ?? reason;
}

/** Why a run stopped, what to do about it and where. */
export function stopText(reason: string): {
  reason: string;
  action: string;
  tab?: EvalsSettingsTab;
} {
  return (
    STOPS[reason] ?? { reason: reasonText(reason), action: "Run again later." }
  );
}

/** The codes a prompt may hold, what ctxflow puts in their place and an example of it. */
export const PROMPT_CODES = [
  {
    code: "{{question}}",
    inserts: "What the user asked",
    example: "How many days are VPN keys valid?",
    sends: "the question",
  },
  {
    code: "{{context}}",
    inserts: "The chunks the model received, numbered, with their source",
    example: "1. Onboarding Runbook: VPN keys stay valid for 90 days.",
    sends: "the retrieved chunks with their source",
  },
  {
    code: "{{tools}}",
    inserts: "The tools called, with their input and result",
    example: "1. search_documents, Result: 5 results",
    sends: "the tool calls with their input and result",
  },
  {
    code: "{{answer}}",
    inserts: "What the app answered. Required",
    example: "VPN keys are valid for 90 days.",
    sends: "the answer",
  },
  {
    code: "{{field}}",
    inserts: "The field this judge fills, with its description",
    example: "groundedness - Does the context support the answer?",
    sends: "the name and description of the field",
  },
  {
    code: "{{values}}",
    inserts: "The values the judge can give",
    example: "0, 0.25, 0.5, 0.75, 1",
    sends: null,
  },
] as const;

/** `a, b and c`. */
function listed(words: readonly string[]): string {
  const last = words.at(-1) ?? "";
  return words.length < 2
    ? last
    : `${words.slice(0, -1).join(", ")} and ${last}`;
}

/** What of a turn leaves for the provider with this prompt, in words. */
export function sentBy(prompt: string): string {
  return listed([
    ...PROMPT_CODES.flatMap((c) =>
      c.sends !== null && prompt.includes(c.code) ? [c.sends] : [],
    ),
    "the text of the prompt",
  ]);
}

/** The address a connection calls: its own, else the public one of its provider. */
export function providerAddress(
  c: Pick<LlmconnectionsConnectionBody, "provider" | "baseUrl">,
): string {
  if (c.baseUrl !== "") return c.baseUrl;
  return c.provider === "anthropic"
    ? "https://api.anthropic.com/v1"
    : "https://api.openai.com/v1";
}

/** `groundedness, 0 to 1`. */
export function judgeField(
  e: Pick<EvalsEvaluatorBody, "field" | "valueType">,
): string {
  return `${e.field}, ${VALUE_TYPE_LABELS[e.valueType].toLowerCase()}`;
}

/** Whose prompt a judge uses now. */
export function promptName(
  e: Pick<EvalsEvaluatorBody, "promptSource" | "version">,
): string {
  return e.version === undefined ? "ctxflow prompt" : "Project prompt";
}

/** Whole numbers with thousands separators. */
export function formatCount(n: number): string {
  return n.toLocaleString("en-US");
}

/**
 * The default model of a judge: what a run is offered (`use`), or why the one that was set cannot be used (`note`).
 */
export function defaultModelOf(
  judge: Pick<EvalsEvaluatorBody, "defaultConnectionId" | "defaultModel">,
  connections: readonly Pick<
    LlmconnectionsConnectionBody,
    "id" | "name" | "keyState"
  >[],
): { use: { connectionId: string; model: string } | null; note: string } {
  const model = judge.defaultModel;
  if (model === null) return { use: null, note: "" };
  const unused = `The default model of this judge (${model}) is not used:`;
  const connection = connections.find(
    (c) => c.id === judge.defaultConnectionId,
  );
  if (connection === undefined)
    return { use: null, note: `${unused} its connection was deleted.` };
  if (connection.keyState === "needs_new_key")
    return {
      use: null,
      note: `${unused} the key of its connection "${connection.name}" has to be replaced.`,
    };
  return { use: { connectionId: connection.id, model }, note: "" };
}
