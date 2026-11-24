import type { C4_VALIDITIES } from "#shared/lineage";

/** Short label of the validity of a chunk in the index (C4). */
export const C4_LABEL: Record<(typeof C4_VALIDITIES)[number], string> = {
  valid: "in index",
  not_valid: "not in index",
  unknown: "index unknown",
  ambiguous: "indexes disagree",
};
