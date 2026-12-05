/**
 * A non-negative number of seconds from the process environment, read at call time (so it also works
 * on Workers); `fallback` when the variable is unset, empty or not such a number.
 */
export function envSeconds(name: string, fallback: number): number {
  const raw = process.env[name]?.trim();
  if (raw === undefined || raw === "") return fallback;
  const value = Number(raw);
  return Number.isFinite(value) && value >= 0 ? value : fallback;
}
