/**
 * Which answers the parts of a view that fill on their own show, decided over all of its reads at once, so
 * that the parts on screen never show the figures of two ranges.
 */

/** One read as the decision sees it. */
export interface BlockState {
  /** False for a read that no range changes: it shows its answer whenever it has one. */
  ranged: boolean;
  /** The range of the answer on screen; null when the read shows none. */
  shown: string | null;
  /** The answer on screen is the one of what the read asks now. */
  fresh: boolean;
  /** How what the read asks now ended; null while it has not. */
  outcome: "answer" | "error" | null;
  /** The view shows its figures and waits for them. */
  needed: boolean;
}

/** Show the newest answer, drop the one on screen, or leave the read as it is. */
type BlockAction = "apply" | "clear" | "keep";

/**
 * The action for each of `reads`, with `range` the one the view asks for now. The screen stays on the range
 * it shows while a part that the view waits for still has older figures and no answer; then it moves to
 * `range` in one step. A read with figures of any other range than the screen's drops them.
 */
export function decideBlocks(
  reads: readonly BlockState[],
  range: string,
): BlockAction[] {
  const behind = reads.find(
    (r) =>
      r.ranged &&
      r.needed &&
      r.shown !== null &&
      !r.fresh &&
      r.outcome === null,
  );
  const screen = behind?.shown ?? range;
  return reads.map((r) => {
    const moves = !r.ranged || screen === range;
    if (moves && r.outcome === "answer") return "apply";
    if (moves && r.outcome === "error") return "clear";
    return !r.ranged || r.shown === null || r.shown === screen
      ? "keep"
      : "clear";
  });
}
