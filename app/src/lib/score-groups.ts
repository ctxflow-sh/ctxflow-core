import { SCORE_SOURCES } from "@/lib/scores";
import type { ScoreBody } from "@/generated/api/types.gen";

/** The scores of one field. */
export interface FieldScores {
  id: string;
  name: string;
  scores: ScoreBody[];
}

/**
 * The scores by field, in the order of `fieldIds` (other fields after, by name), and in a field by kind of
 * author in the order of the legend.
 */
export function byField(
  scores: readonly ScoreBody[],
  fieldIds: readonly string[] = [],
): FieldScores[] {
  const groups = new Map<string, FieldScores>();
  for (const s of scores) {
    const group = groups.get(s.fieldId) ?? {
      id: s.fieldId,
      name: s.field,
      scores: [],
    };
    group.scores.push(s);
    groups.set(s.fieldId, group);
  }
  for (const group of groups.values())
    group.scores.sort(
      (a, b) =>
        SCORE_SOURCES.indexOf(a.source) - SCORE_SOURCES.indexOf(b.source),
    );
  const place = (id: string): number => {
    const at = fieldIds.indexOf(id);
    return at === -1 ? fieldIds.length : at;
  };
  return [...groups.values()].sort(
    (a, b) => place(a.id) - place(b.id) || a.name.localeCompare(b.name),
  );
}
