/**
 * Fixed state palette: green ok, amber attention, red failed, grey not an issue or not measured.
 * Aqua is never a state: it marks links and actions only.
 */
export type StateTone = "ok" | "attention" | "failed" | "neutral";

/** Text colour of a tone. */
export const TONE_TEXT: Record<StateTone, string> = {
  ok: "text-success",
  attention: "text-warning",
  failed: "text-destructive",
  neutral: "text-muted-foreground",
};

/** Bar colour of a tone. */
export const TONE_BAR: Record<StateTone, string> = {
  ok: "bg-success",
  attention: "bg-warning",
  failed: "bg-destructive",
  neutral: "bg-muted-foreground/60",
};
