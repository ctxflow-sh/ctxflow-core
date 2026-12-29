/** Differences between two texts, line by line, with the changed words of a changed line. */

type DiffKind = "same" | "removed" | "added";

/** A run of a line; `changed` marks the words the other text does not have there. */
interface DiffSegment {
  text: string;
  changed: boolean;
}

export interface DiffLine {
  kind: DiffKind;
  segments: DiffSegment[];
  /** Number of the line in the first text; null for an added one. */
  oldLine: number | null;
  /** Number of the line in the second text; null for a removed one. */
  newLine: number | null;
}

interface Step {
  kind: DiffKind;
  value: string;
}

/** Above this size the common parts inside a change are not looked for: the table would be too large. */
const MAX_CELLS = 4_000_000;

/** The longest common subsequence of two lists, as the steps that turn the first into the second. */
function commonSteps(before: string[], after: string[]): Step[] {
  const removed = (value: string): Step => ({ kind: "removed", value });
  const added = (value: string): Step => ({ kind: "added", value });
  const width = after.length + 1;
  if ((before.length + 1) * width > MAX_CELLS)
    return [...before.map(removed), ...after.map(added)];
  // lengths[i * width + j]: the common length of before from i and after from j.
  const lengths = new Uint32Array((before.length + 1) * width);
  const at = (i: number, j: number): number => lengths[i * width + j] ?? 0;
  for (let i = before.length - 1; i >= 0; i--)
    for (let j = after.length - 1; j >= 0; j--)
      lengths[i * width + j] =
        before[i] === after[j]
          ? at(i + 1, j + 1) + 1
          : Math.max(at(i + 1, j), at(i, j + 1));
  const steps: Step[] = [];
  let i = 0;
  let j = 0;
  while (i < before.length || j < after.length) {
    const left = before[i];
    const right = after[j];
    if (left !== undefined && left === right) {
      steps.push({ kind: "same", value: left });
      i++;
      j++;
    } else if (
      left !== undefined &&
      (right === undefined || at(i + 1, j) >= at(i, j + 1))
    ) {
      steps.push(removed(left));
      i++;
    } else if (right !== undefined) {
      steps.push(added(right));
      j++;
    }
  }
  return steps;
}

/** Steps between two lists; the start and the end they share are set aside first. */
function diffSteps(before: string[], after: string[]): Step[] {
  let start = 0;
  while (start < before.length && before[start] === after[start]) start++;
  let end = 0;
  const room = Math.min(before.length, after.length) - start;
  while (end < room && before.at(-1 - end) === after.at(-1 - end)) end++;
  const same = (value: string): Step => ({ kind: "same", value });
  return [
    ...before.slice(0, start).map(same),
    ...commonSteps(
      before.slice(start, before.length - end),
      after.slice(start, after.length - end),
    ),
    ...before.slice(before.length - end).map(same),
  ];
}

const words = (line: string): string[] =>
  line.match(/[\p{L}\p{N}_]+|\s+|./gu) ?? [];

/** The segments of one side of a changed line, from the steps of the two lines. */
function sideSegments(steps: Step[], side: "removed" | "added"): DiffSegment[] {
  const kept = steps.filter((s) => s.kind === "same" || s.kind === side);
  const segments: DiffSegment[] = [];
  kept.forEach((step, index) => {
    // A space between two changed words belongs to the change.
    const changed =
      step.kind === side ||
      (step.value.trim() === "" &&
        kept[index - 1]?.kind === side &&
        kept[index + 1]?.kind === side);
    const last = segments.at(-1);
    if (last?.changed === changed) last.text += step.value;
    else segments.push({ text: step.value, changed });
  });
  return segments;
}

/** A run of removed and added lines: the nth removed line is compared with the nth added one. */
function changedLines(removed: string[], added: string[]): DiffLine[] {
  const pairs = Array.from(
    { length: Math.min(removed.length, added.length) },
    (_, i) => diffSteps(words(removed[i] ?? ""), words(added[i] ?? "")),
  );
  const lines = (values: string[], kind: "removed" | "added"): DiffLine[] =>
    values.map((text, i) => {
      const steps = pairs[i];
      return {
        kind,
        segments:
          steps === undefined
            ? [{ text, changed: true }]
            : sideSegments(steps, kind),
        oldLine: null,
        newLine: null,
      };
    });
  return [...lines(removed, "removed"), ...lines(added, "added")];
}

const linesOf = (text: string): string[] => text.split(/\r\n?|\n/);

/** The lines of two texts in reading order: the removed ones of a change before the added ones. */
export function diffLines(before: string, after: string): DiffLine[] {
  const out: DiffLine[] = [];
  let removed: string[] = [];
  let added: string[] = [];
  const flush = (): void => {
    // One by one: a spread of very many lines overflows the call stack.
    for (const line of changedLines(removed, added)) out.push(line);
    removed = [];
    added = [];
  };
  for (const step of diffSteps(linesOf(before), linesOf(after))) {
    if (step.kind === "removed") removed.push(step.value);
    else if (step.kind === "added") added.push(step.value);
    else {
      flush();
      out.push({
        kind: "same",
        segments: [{ text: step.value, changed: false }],
        oldLine: null,
        newLine: null,
      });
    }
  }
  flush();
  let oldLine = 0;
  let newLine = 0;
  for (const line of out) {
    if (line.kind !== "added") line.oldLine = ++oldLine;
    if (line.kind !== "removed") line.newLine = ++newLine;
  }
  return out;
}
