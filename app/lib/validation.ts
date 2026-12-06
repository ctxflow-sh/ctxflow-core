/** Parses the raw value of a number input: an empty or non-numeric field is `null`, never 0. */
export function parseNumberInput(raw: string | number): number | null {
  if (raw === "") return null;
  const value = Number(raw);
  return Number.isFinite(value) ? value : null;
}

/** Message for a number outside the integer range `min`..`max` (empty included), or null when it is valid. */
export function integerRangeError(
  value: number | null,
  min: number,
  max: number,
): string | null {
  if (value !== null && Number.isInteger(value) && value >= min && value <= max)
    return null;
  return `Enter a whole number from ${min} to ${max}.`;
}
