/** The list rotated to start at `minute mod length`, so each element leads a run in turn. */
export function rotated<T>(list: readonly T[], minute: number): T[] {
  if (list.length === 0) return [];
  const start = minute % list.length;
  return [...list.slice(start), ...list.slice(0, start)];
}
