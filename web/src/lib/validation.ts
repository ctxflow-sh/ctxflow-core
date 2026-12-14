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
