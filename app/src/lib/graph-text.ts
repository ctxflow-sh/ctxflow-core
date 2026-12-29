/** The text of a graph node: how a long label is cut and how wide its card is. */

/** The longest label of a node; longer ones are cut with an ellipsis. */
const MAX_LABEL = 24;
/** Height and least width of a node card. */
export const NODE_H = 52;
export const MIN_W = 96;
/** Approximate width of a character at the label and the sub-label size. */
const LABEL_CHAR = 8.6;
const SUB_CHAR = 7.2;

/** Cut at `MAX_LABEL` characters with an ellipsis. */
export function cut(text: string): string {
  return text.length <= MAX_LABEL ? text : `${text.slice(0, MAX_LABEL - 1)}…`;
}

/** Width of a card from its two lines, between `MIN_W` and `max`; `pad` is what the label line takes beside its text. */
export function nodeWidth(
  label: string,
  sub: string | null,
  { pad, max }: { pad: number; max: number },
): number {
  const text = Math.max(
    label.length * LABEL_CHAR + pad,
    (sub?.length ?? 0) * SUB_CHAR + 18,
  );
  return Math.min(max, Math.max(MIN_W, Math.ceil(text)));
}
