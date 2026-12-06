/** The list rotated to start at `minute mod length`, so each element leads a run in turn. */
export function rotated<T>(list: readonly T[], minute: number): T[] {
  if (list.length === 0) return [];
  const start = minute % list.length;
  return [...list.slice(start), ...list.slice(0, start)];
}

/** `rotated` at the current minute: the start of a sweep run, so a cut run never starves the end of the list. */
export function rotatedNow<T>(list: readonly T[]): T[] {
  return rotated(list, Math.floor(Date.now() / 60_000));
}
