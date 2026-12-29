/**
 * Why a figure of Overview is not measured when the environment lacks a signal: the name of the signal and
 * its guide. The detail of the integration stays on the pages of that data.
 */
import { SIGNAL_CATALOG } from "#shared/capabilities";
import type { AnalyticsHealthBody as Health } from "@/generated/api/types.gen";

/** The short "why" of `figure`; null when no missing signal explains it. */
export function missingSignal(
  health: Health,
  figure: string,
): { text: string; unlockedBy: null; docsPath: string | null } | null {
  const missing = health.notMeasured.find((n) => n.figure === figure);
  return missing
    ? {
        text: `Not received yet: ${SIGNAL_CATALOG[missing.signal].name}`,
        unlockedBy: null,
        docsPath: missing.docsPath,
      }
    : null;
}
