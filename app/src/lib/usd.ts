/**
 * US dollar figures of the cost views. The API sends prices and amounts as decimal strings (at most 6 decimals for a
 * price and 12 for an amount), so the arithmetic is done on integers of one trillionth of a dollar, never on floats.
 */

const PICO_DIGITS = 12;
const PICO = 10n ** BigInt(PICO_DIGITS);
const TOKENS_PER_PRICE = 1_000_000n;

/** A decimal string (`"2"`, `"0.0203"`) in trillionths of a dollar. */
function toPico(decimal: string): bigint {
  const [whole = "0", fraction = ""] = decimal.split(".");
  return (
    BigInt(whole) * PICO +
    BigInt(fraction.padEnd(PICO_DIGITS, "0").slice(0, PICO_DIGITS))
  );
}

/** Rounds to `decimals`, half up or down, and writes it with thousands separators. */
function fixed(pico: bigint, decimals: number, down = false): string {
  const unit = 10n ** BigInt(PICO_DIGITS - decimals);
  const rounded = (pico + (down ? 0n : unit / 2n)) / unit;
  const scale = 10n ** BigInt(decimals);
  const whole = (rounded / scale).toLocaleString("en-US");
  return `${whole}.${String(rounded % scale).padStart(decimals, "0")}`;
}

/** Four decimals below $0.10 and two from there; `< $0.0001` for less than that, `$0` for nothing. */
function formatPico(pico: bigint, down = false): string {
  if (pico === 0n) return "$0";
  if (pico < PICO / 10_000n) return "< $0.0001";
  return `$${fixed(pico, pico < PICO / 10n ? 4 : 2, down)}`;
}

/** An amount of the API as it is shown. */
export function formatAmount(amount: string): string {
  return formatPico(toPico(amount));
}

/** A known minimum, the amount of a partial cost: how it is written and how it is said. */
export interface Minimum {
  sign: "≥" | ">";
  words: "At least" | "More than";
  value: string;
}

/** Rounded down, never up; less than $0.0001 is only said to be more than nothing. */
export function minimumAmount(amount: string): Minimum {
  const pico = toPico(amount);
  if (pico > 0n && pico < PICO / 10_000n)
    return { sign: ">", words: "More than", value: "$0" };
  return { sign: "≥", words: "At least", value: formatPico(pico, true) };
}

/** `at least $0.0124`, inside a sentence. */
export function spokenMinimum(amount: string): string {
  const { words, value } = minimumAmount(amount);
  return `${words.toLowerCase()} ${value}`;
}

/** What `tokens` cost at a price per 1M tokens, as it is shown. */
export function formatTokensCost(tokens: number, pricePer1M: string): string {
  return formatPico((BigInt(tokens) * toPico(pricePer1M)) / TOKENS_PER_PRICE);
}

/** A price per 1M tokens with all its decimals, and two at least: `$2.50`, `$0.075`. */
export function formatPrice(price: string): string {
  const [whole = "0", fraction = ""] = price.split(".");
  return `$${BigInt(whole).toLocaleString("en-US")}.${fraction.padEnd(2, "0")}`;
}
