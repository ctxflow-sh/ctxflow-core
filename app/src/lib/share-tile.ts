/** A share as a tile says it, green when nothing is wrong. */
import type { AnalyticsRatio as Ratio } from "@/generated/api/types.gen";
import { formatRatio } from "./format";
import { formatCount } from "./overview";
import type { StateTone } from "./state-tone";

/** The value, sub-line, bar and tone of `value` over `unit`s; `bad` is the tone above 0. */
export function shareOf(value: Ratio, unit: string, bad: StateTone) {
  return {
    value: formatRatio(value.ratio) ?? "—",
    sub: `${formatCount(value.numerator)} of ${formatCount(value.denominator)} ${unit}`,
    ratio: value.ratio,
    tone: value.numerator === 0 ? ("ok" as const) : bad,
  };
}
