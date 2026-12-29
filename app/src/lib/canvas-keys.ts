/** The arrow keys of the graph canvas: which stop (a node or a pressable edge) is next in a direction. */

/** A place the keys can go, at its centre in canvas pixels. */
export interface Stop {
  key: string;
  x: number;
  y: number;
}

/** The unit step of each arrow key. */
export const DIRECTIONS: Record<string, [number, number]> = {
  ArrowRight: [1, 0],
  ArrowLeft: [-1, 0],
  ArrowDown: [0, 1],
  ArrowUp: [0, -1],
};

/** The nearest stop in the direction of the key, favouring the one in line with the current. */
export function neighbour(
  stops: readonly Stop[],
  from: Stop,
  [dx, dy]: [number, number],
): string | null {
  let best: string | null = null;
  let bestScore = Infinity;
  for (const t of stops) {
    const ax = t.x - from.x;
    const ay = t.y - from.y;
    const along = ax * dx + ay * dy;
    const across = Math.abs(ax * dy) + Math.abs(ay * dx);
    const score = along + 2 * across;
    if (t.key !== from.key && along > 1 && score < bestScore) {
      best = t.key;
      bestScore = score;
    }
  }
  return best;
}
