/** Look of the rounded filter chip (Conversations' issue chips, group-by, kinds): one base, on or off. */
const CHIP_BASE =
  "inline-flex min-h-6 min-w-6 shrink-0 items-center justify-center gap-1.5 rounded-full border px-2.5 py-0.5 text-xs outline-none transition-colors focus-visible:ring-[3px] focus-visible:ring-ring/50";

/** The chip's classes; `on` marks the chosen one. */
export function chipClass(on: boolean): string[] {
  return [
    CHIP_BASE,
    on
      ? "border-foreground/40 bg-secondary text-foreground"
      : "border-border text-muted-foreground hover:text-foreground",
  ];
}

/** The look of a small button that opens one filter of a view. */
export const FILTER_BUTTON =
  "inline-flex h-7 shrink-0 items-center gap-1 rounded-md border border-border px-2 text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50";
