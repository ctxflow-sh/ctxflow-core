/** What a person filled and has not saved, against what is saved: the scores a save sends. */
import type {
  EvalsFieldBody,
  EvalsNewScore,
  ScoreBody,
} from "@/generated/api/types.gen";

export type Value = number | boolean | string;

export interface Filled {
  values: Record<string, Value>;
  comments: Record<string, string>;
}

/** What a score is about: one answer, or a whole conversation. */
export type ScoreTarget = { traceId: string } | { conversationRef: string };

/** The key under which a page keeps the draft of a target. */
export const targetKey = (target: ScoreTarget): string =>
  "traceId" in target ? target.traceId : target.conversationRef;

/** A score given to the whole target, not to a span or a document of it. */
const ofWholeTarget = (s: ScoreBody): boolean =>
  s.spanId === null && s.itemRef === null;

/** The scores given to the whole target, by field. */
export const byField = (scores: readonly ScoreBody[]): Map<string, ScoreBody> =>
  new Map(scores.filter(ofWholeTarget).map((s) => [s.fieldId, s]));

/** False for a saved score that a write of `fields` replaces: one of the whole target, of one of them. */
export const keptAfterWrite = (
  s: ScoreBody,
  fields: ReadonlySet<string>,
): boolean => !ofWholeTarget(s) || !fields.has(s.fieldId);

/** The saved value of a field; undefined when it has none. */
export function valueIn(
  scores: ReadonlyMap<string, ScoreBody>,
  id: string,
): Value | undefined {
  const s = scores.get(id);
  return s?.number ?? s?.like ?? s?.text ?? undefined;
}

/** A value or comment filled here that is not what is saved. */
export function isUnsaved(
  draft: Filled,
  scores: ReadonlyMap<string, ScoreBody>,
  id: string,
): boolean {
  const value = draft.values[id];
  const comment = draft.comments[id];
  return (
    // A text typed and erased again, over no saved value, leaves nothing to save.
    (value !== undefined &&
      value !== valueIn(scores, id) &&
      !(value === "" && !scores.has(id))) ||
    (comment !== undefined &&
      comment.trim() !== (scores.get(id)?.comment ?? ""))
  );
}

export interface Change {
  name: string;
  score: EvalsNewScore & { fieldId: string };
}

/** The scores a save sends over `scores`: what was changed, on a field that has a value. */
export function changesOver(
  draft: Filled,
  scores: ReadonlyMap<string, ScoreBody>,
  fields: readonly EvalsFieldBody[],
  noText: boolean,
): Change[] {
  return fields.flatMap((f) => {
    const value = draft.values[f.id] ?? valueIn(scores, f.id);
    if (value === undefined || value === "" || !isUnsaved(draft, scores, f.id))
      return [];
    // What was not touched here goes as it is saved now, so it is not cleared.
    const comment = (
      draft.comments[f.id] ??
      scores.get(f.id)?.comment ??
      ""
    ).trim();
    return [
      {
        name: f.name,
        score: {
          fieldId: f.id,
          ...(typeof value === "number" ? { number: value } : {}),
          ...(typeof value === "boolean" ? { like: value } : {}),
          ...(typeof value === "string" ? { text: value } : {}),
          ...(comment === "" || noText ? {} : { comment }),
        },
      },
    ];
  });
}

/** Drops from the draft what was sent; what was changed meanwhile stays, unsaved. */
export function dropSent(draft: Filled, sent: readonly Change[]): void {
  for (const { score } of sent) {
    const { fieldId: id } = score;
    if (draft.values[id] === (score.number ?? score.like ?? score.text))
      Reflect.deleteProperty(draft.values, id);
    if (draft.comments[id]?.trim() === (score.comment ?? ""))
      Reflect.deleteProperty(draft.comments, id);
  }
}
