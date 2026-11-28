/**
 * Lexical overlap scorer (`lexical-overlap-v1`): the share of an answer's word 3-grams that an
 * item contains. A port of the SDK and collector scorer; the shared conformance vectors
 * (`server/semconv/conformance/usage-score.json`) pin it. Pure.
 */

/** Method written on the usage rows (`ctxflow.usage.method`). */
export const METHOD = "lexical-overlap-v1";

/** Score at or above which an item counts as used. */
export const DEFAULT_THRESHOLD = 0.2;

/** Words per shingle. */
const SHINGLE_SIZE = 3;

/** A retrieved item: its id and its text ("" when the span carried none). */
export interface Doc {
  id: string;
  text: string;
}

/** The score of one retrieved item. `used` is `score >= threshold`. */
export interface ItemScore {
  id: string;
  score: number;
  used: boolean;
}

// Probes for the canonical combining class. NFD sorts adjacent marks by class, so a mark that
// moves past a class-1 mark has a class above 1, and one that a class-7 mark moves past has a
// class below 7 (that is, 1 to 6). The engine's Unicode tables then decide, as the SDK's do.
const CLASS_1 = "̴";
const CLASS_7 = "़";

/** True when the canonical combining class of `ch` (a code point after NFKD) is not 0. */
function hasCombiningClass(ch: string): boolean {
  const above = `${ch}${CLASS_1}`;
  if (above.normalize("NFD") !== above) return true;
  const below = `${CLASS_7}${ch}`;
  return below.normalize("NFD") !== below;
}

/**
 * Lowercases, strips accents (NFKD, drops combining marks) and splits into runs of [a-z0-9].
 * Combining marks are removed before splitting, so they never separate a word.
 */
function words(text: string): string[] {
  const plain = text.toLowerCase().normalize("NFKD");
  const out: string[] = [];
  let cur = "";
  for (const ch of plain) {
    if ((ch >= "a" && ch <= "z") || (ch >= "0" && ch <= "9")) {
      cur += ch;
    } else if (ch > "\u007f" && hasCombiningClass(ch)) {
      // combining mark: dropped, not a separator
    } else if (cur !== "") {
      out.push(cur);
      cur = "";
    }
  }
  if (cur !== "") out.push(cur);
  return out;
}

/** Every run of three consecutive words (the whole text if it is shorter). */
function shingles(tokens: readonly string[]): Set<string> {
  const out = new Set<string>();
  if (tokens.length === 0) return out;
  if (tokens.length <= SHINGLE_SIZE) {
    out.add(tokens.join(" "));
    return out;
  }
  for (let i = 0; i + SHINGLE_SIZE <= tokens.length; i += 1) {
    out.add(tokens.slice(i, i + SHINGLE_SIZE).join(" "));
  }
  return out;
}

/**
 * Rounds a double in [0, 1] to 4 decimals, half to even on its exact binary value, like Python
 * `round(x, 4)`. `toFixed` is exact too, but it breaks a tie upward, so the double is taken
 * apart and rounded in integers.
 */
function round4(x: number): number {
  if (x <= 0 || Number.isNaN(x)) return 0;
  if (x >= 1) return 1;
  const view = new DataView(new ArrayBuffer(8));
  view.setFloat64(0, x);
  const bits = view.getBigUint64(0);
  const exponent = Number((bits >> 52n) & 0x7ffn);
  const fraction = bits & 0xfffffffffffffn;
  // x = mantissa * 2^-shift, with shift > 0 because x < 1.
  const mantissa = exponent === 0 ? fraction : fraction | (1n << 52n);
  const shift = BigInt((exponent === 0 ? 1 : exponent) - 1075) * -1n;
  const scaled = mantissa * 10_000n;
  const unit = 1n << shift;
  let q = scaled >> shift;
  const rest = scaled - q * unit;
  const twice = rest * 2n;
  if (twice > unit || (twice === unit && (q & 1n) === 1n)) q += 1n;
  return Number(q) / 10_000;
}

/**
 * Scores each (id, text) item against `answer`: the share of the answer's word 3-grams found in
 * the item, rounded to 4 decimals.
 */
export function scoreItems(
  answer: string,
  items: readonly Doc[],
  threshold: number,
): ItemScore[] {
  const ans = shingles(words(answer));
  return items.map((item) => {
    let score = 0;
    if (ans.size > 0) {
      const own = shingles(words(item.text));
      let hit = 0;
      for (const s of ans) if (own.has(s)) hit += 1;
      score = round4(hit / ans.size);
    }
    return { id: item.id, score, used: score >= threshold };
  });
}

/** Whitespace of Python's `str.strip()`: Unicode White_Space plus U+001C to U+001F. */
const BLANK_CHARS =
  "[\\t-\\r\\u001c-\\u001f \\u0085\\u00a0\\u1680\\u2000-\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000]";
const BLANK = new RegExp(`^${BLANK_CHARS}*$`);
const LEADING_BLANK = new RegExp(`^${BLANK_CHARS}+`);

/** True when `text` is empty or only whitespace. */
function isBlank(text: string): boolean {
  return BLANK.test(text);
}

/** `text` without its leading whitespace (the set of {@link isBlank}). */
export function trimStartBlank(text: string): string {
  return text.replace(LEADING_BLANK, "");
}

/** The item text rule of the SDK: the string when it is not blank, else "". */
export function asText(value: unknown): string {
  return typeof value === "string" && !isBlank(value) ? value : "";
}
