/** Folding of the long runs of a list that say nothing new. */

/** A row to show, or a run that is folded; `at` is the index of its first row. */
export type Folded<Row> =
  { at: number; row: Row } | { at: number; hidden: number };

/** Rows kept at each side of a folded run, and the shortest run that is worth folding. */
const CONTEXT = 3;
const WORTH = 50;

/** The index of the first row from `start` that is not quiet; the length of the rows when there is none. */
function quietEnd<Row>(
  rows: readonly Row[],
  quiet: (row: Row) => boolean,
  start: number,
): number {
  let end = start;
  while (end < rows.length) {
    const row = rows[end];
    if (row === undefined || !quiet(row)) break;
    end++;
  }
  return end;
}

/**
 * The rows with every long run of `quiet` ones folded, but for the few next to the others. A run whose `at` is in
 * `opened` is shown whole.
 */
export function foldRuns<Row>(
  rows: readonly Row[],
  quiet: (row: Row) => boolean,
  opened: ReadonlySet<number>,
): Folded<Row>[] {
  const out: Folded<Row>[] = [];
  const show = (from: number, to: number): void => {
    rows.slice(from, to).forEach((row, i) => out.push({ at: from + i, row }));
  };
  let start = 0;
  while (start < rows.length) {
    const end = quietEnd(rows, quiet, start);
    const from = start === 0 ? 0 : start + CONTEXT;
    const to = end === rows.length ? end : end - CONTEXT;
    if (to - from >= WORTH && !opened.has(from)) {
      show(start, from);
      out.push({ at: from, hidden: to - from });
      show(to, end + 1);
    } else show(start, end + 1);
    start = end + 1;
  }
  return out;
}
