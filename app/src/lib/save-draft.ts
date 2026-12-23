/** Saves what a page holds of one target without its form: for a move that must not leave anything behind. */
import {
  byField,
  changesOver,
  dropSent,
  isUnsaved,
  type Filled,
  type ScoreTarget,
} from "@/lib/annotation";
import { timeLimit } from "@/lib/time-limit";
import { createScore, listScores } from "@/generated/api/sdk.gen";
import type { EvalsFieldBody } from "@/generated/api/types.gen";

export interface Saved {
  /** Names of the fields that were saved. */
  names: string[];
  commentDropped: boolean;
}

/** What is left unsaved stays in the draft. */
export async function saveDraft(input: {
  path: { projectId: string; environmentId: string };
  target: ScoreTarget;
  draft: Filled;
  /** The fields asked of this target. */
  fields: readonly EvalsFieldBody[];
  author: string;
  noText: boolean;
}): Promise<Saved> {
  const { path, target, draft, fields, author, noText } = input;
  const signal = timeLimit();
  const { data } = await listScores({
    signal,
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
      signal,
      throwOnError: true,
    });
    commentDropped = written.data.commentDropped;
    dropSent(draft, changes);
  }
  // What was typed back to what is saved is not something to lose.
  const sent = new Set(changes.map((c) => c.score.fieldId));
  for (const id of new Set([
    ...Object.keys(draft.values),
    ...Object.keys(draft.comments),
  ]))
    if (!sent.has(id) && !isUnsaved(draft, saved, id)) {
      Reflect.deleteProperty(draft.values, id);
      Reflect.deleteProperty(draft.comments, id);
    }
  return { names: changes.map((c) => c.name), commentDropped };
}
