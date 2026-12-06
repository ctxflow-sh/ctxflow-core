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

/**
 * Light "looks like an email" check: `local@name.tld`, no whitespace, one `@`, a dot inside the domain
 * (linear, no regex backtracking). It only catches typos; the server has the final word.
 */
function isValidEmail(text: string): boolean {
  const [local, domain, ...rest] = text.split("@");
  if (/\s/.test(text) || !local || domain === undefined || rest.length > 0)
    return false;
  return domain.slice(1, -1).includes(".");
}

/** Message for an email field (empty included), or null when it is valid. Pass the trimmed value. */
export function emailError(text: string): string | null {
  return isValidEmail(text) ? null : "Enter a valid email address.";
}

/** Message for a required text field left empty (`field`: `a name`), or null when it has text. Pass the trimmed value. */
export function requiredError(text: string, field: string): string | null {
  return text === "" ? `Enter ${field}.` : null;
}
