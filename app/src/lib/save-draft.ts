/** Saves what a page holds of one target without its form: for a move that must not leave anything behind. */
import {
  byField,
  changesOver,
  dropSent,
  isUnsaved,
  type Filled,
  type ScoreTarget,
} from "@/lib/annotation";
import { createScore, listScores } from "@/generated/api/sdk.gen";
import type { EvalsFieldBody } from "@/generated/api/types.gen";

/** What is left unsaved stays in the draft; true when a comment was not kept by the server. */
export async function saveDraft(input: {
  path: { projectId: string; environmentId: string };
  target: ScoreTarget;
  draft: Filled;
  /** The fields asked of this target. */
  fields: readonly EvalsFieldBody[];
  author: string;
  noText: boolean;
}): Promise<boolean> {
  const { path, target, draft, fields, author, noText } = input;
  const { data } = await listScores({
    path,
    query: { ...target, source: "human", author, limit: 100 },
    throwOnError: true,
  });
  const saved = byField(data.items);
  const changes = changesOver(draft, saved, fields, noText);
  let commentDropped = false;
  if (changes.length > 0) {
    const written = await createScore({
      path,
      body: { ...target, scores: changes.map((c) => c.score) },
      throwOnError: true,
    });
    commentDropped = written.data.commentDropped;
    dropSent(draft, changes);
  }
  // What was typed back to what is saved is not something to lose.
  for (const id of new Set([
    ...Object.keys(draft.values),
    ...Object.keys(draft.comments),
  ]))
    if (
      !isUnsaved(draft, saved, id) &&
      !changes.some((c) => c.score.fieldId === id)
    ) {
      Reflect.deleteProperty(draft.values, id);
      Reflect.deleteProperty(draft.comments, id);
    }
  return commentDropped;
}
