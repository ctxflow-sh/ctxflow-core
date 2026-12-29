import type { LocationQueryRaw } from "vue-router";
import { z } from "zod";
import { ApiError, errorMessage } from "@/lib/errors";
import type { ScoreBody } from "@/generated/api/types.gen";

/** Who can give a score, in the order the legend shows them. */
export const SCORE_SOURCES = ["human", "judge", "end_user", "api"] as const;
export type ScoreSource = (typeof SCORE_SOURCES)[number];
export type ScoreValueType = ScoreBody["valueType"];

export const SOURCE_LABELS: Record<ScoreSource, string> = {
  human: "Person",
  judge: "Judge",
  end_user: "End user",
  api: "Your code",
};

/** What a field is filled about. */
export const APPLIES_TO = ["answer", "conversation"] as const;
export const APPLIES_TO_LABELS: Record<(typeof APPLIES_TO)[number], string> = {
  answer: "Answer",
  conversation: "Conversation",
};

/** The value types of a field, with what each is for. */
export const VALUE_TYPES = ["like", "number", "text"] as const;
export const VALUE_TYPE_LABELS: Record<ScoreValueType, string> = {
  like: "Like or dislike",
  number: "0 to 1",
  text: "Text",
};
export const VALUE_TYPE_USES: Record<ScoreValueType, string> = {
  like: "is the fastest to fill.",
  number:
    "is for answers that can be partly right; 1 is always the best value.",
  text: "is for notes and has no average.",
};

/** Where a score falls on the 0 to 1 scale (like is 1, dislike 0); null for a text. */
export function scorePosition(score: ScoreBody): number | null {
  if (score.valueType === "text") return null;
  if (score.valueType === "like")
    return score.like === null ? null : Number(score.like);
  return score.number;
}

/** The choices of a "Given by" select. */
export const SOURCE_OPTIONS = [
  { value: "", label: "Any" },
  ...SCORE_SOURCES.map((s) => ({ value: s, label: SOURCE_LABELS[s] })),
];

/** The value of a score as text. */
export function scoreValueText(score: ScoreBody): string {
  if (score.textExpired && score.valueType === "text") return "Text expired";
  if (score.valueType === "text") return score.text ?? "No text";
  if (score.valueType === "like") return score.like ? "Like" : "Dislike";
  return score.number === null ? "No value" : score.number.toFixed(2);
}

/** Who gave a score: the person's name, or the kind of source with its reference. */
export function scoreAuthor(score: ScoreBody): string {
  if (score.source === "human") return score.authorName ?? "A person";
  const label = SOURCE_LABELS[score.source];
  return score.author === "" || score.source === "judge"
    ? label
    : `${label} · ${score.author}`;
}

/** What a list keeps: what holds a current score of one field, optionally of one source and in a range. */
export interface ScoreFilterValue {
  fieldId: string;
  source: ScoreSource | null;
  min: number | null;
  max: number | null;
}

/** The URL (and API) params of a score filter. */
export const SCORE_FILTER_KEYS = [
  "scoreFieldId",
  "scoreSource",
  "scoreMin",
  "scoreMax",
] as const;

function bound(text: string): number | null {
  if (text.trim() === "") return null;
  const n = Number(text);
  return n >= 0 && n <= 1 ? n : null;
}

/** The score filter of the URL params (`param` returns "" when absent); null without a field. */
export function parseScoreFilter(
  param: (name: string) => string,
): ScoreFilterValue | null {
  const fieldId = param("scoreFieldId");
  if (fieldId === "" || fieldId.length > 256) return null;
  return {
    fieldId,
    source: SCORE_SOURCES.find((s) => s === param("scoreSource")) ?? null,
    min: bound(param("scoreMin")),
    max: bound(param("scoreMax")),
  };
}

/** The API query of a score filter (empty for none). */
export function scoreFilterParams(filter: ScoreFilterValue | null): {
  scoreFieldId?: string;
  scoreSource?: ScoreSource;
  scoreMin?: number;
  scoreMax?: number;
} {
  if (filter === null) return {};
  return {
    scoreFieldId: filter.fieldId,
    ...(filter.source === null ? {} : { scoreSource: filter.source }),
    ...(filter.min === null ? {} : { scoreMin: filter.min }),
    ...(filter.max === null ? {} : { scoreMax: filter.max }),
  };
}

/** The URL query of a score filter (empty for none). */
export function scoreFilterQuery(
  filter: ScoreFilterValue | null,
): LocationQueryRaw & Record<string, string> {
  return Object.fromEntries(
    Object.entries(scoreFilterParams(filter)).map(([k, v]) => [k, String(v)]),
  );
}

const zFieldLimit = z.object({
  code: z.literal("limit_reached"),
  max: z.number(),
});

/** The message of a failed change of the fields of a project: a limit says what it limits. */
export function fieldErrorMessage(error: unknown, fallback: string): string {
  const limit = zFieldLimit.safeParse(
    error instanceof ApiError ? error.data : undefined,
  );
  return limit.success
    ? `This project has its maximum of ${limit.data.max} active annotation fields. Remove one to add another.`
    : errorMessage(error, fallback);
}

const zIssues = z.object({
  issues: z.array(
    z.object({
      path: z.array(z.union([z.string(), z.number()])),
      message: z.string(),
    }),
  ),
});

/** The message of a failed save of scores: an issue of one score names its field, not its place in the batch. */
export function scoreErrorMessage(
  error: unknown,
  /** The name of the field of each score sent, in order. */
  sent: readonly string[],
  fallback: string,
): string {
  const parsed = zIssues.safeParse(
    error instanceof ApiError ? error.data : undefined,
  );
  const named = (parsed.data?.issues ?? []).flatMap(({ path, message }) => {
    const name = typeof path[1] === "number" ? sent[path[1]] : undefined;
    return path[0] === "scores" && name !== undefined
      ? [`${name}: ${message}`]
      : [];
  });
  return named.length > 0
    ? named.slice(0, 3).join("; ")
    : errorMessage(error, fallback);
}

/** The choices of a filter on a like field. */
export const LIKE_OPTIONS = [
  { value: "", label: "Any" },
  { value: "1", label: "Like" },
  { value: "0", label: "Dislike" },
];

/** A bound of a number filter as typed: null when empty; undefined when it is not a number from 0 to 1. */
export function parseBound(text: string | number): number | null | undefined {
  const t = String(text).trim();
  if (t === "") return null;
  const n = Number(t);
  return n >= 0 && n <= 1 ? n : undefined;
}

/** What is wrong with a pair of bounds that `boundsInvalid` rejects. */
export const BOUNDS_HINT =
  "Give numbers from 0 to 1, the first not above the second.";

/** True when a typed bound is not a number from 0 to 1, or the lower one is above the upper one. */
export function boundsInvalid(
  from: string | number,
  to: string | number,
): boolean {
  const min = parseBound(from);
  const max = parseBound(to);
  if (min === undefined || max === undefined) return true;
  return min !== null && max !== null && min > max;
}
