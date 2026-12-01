/** Lowercase, hyphen-separated, URL-safe slug. Returns "" when nothing is left. */
export function slugify(value: string): string {
  const hyphenated = value
    .normalize("NFKD")
    .replace(/[̀-ͯ]/g, "")
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-");
  // Trim hyphens by index: `/-+$/` backtracks quadratically on a long run of hyphens.
  let start = 0;
  let end = hyphenated.length;
  while (start < end && hyphenated[start] === "-") start++;
  while (end > start && hyphenated[end - 1] === "-") end--;
  return hyphenated.slice(start, end).slice(0, 48);
}
