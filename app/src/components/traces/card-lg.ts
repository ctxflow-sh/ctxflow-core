/**
 * The card classes of `lib/table-cards.ts` with the break at `lg` instead of `md`: the trace and span
 * lists have six columns, which do not fit the area between `md` and `lg` (a sidebar takes a third of it).
 * Written out in full, as Tailwind reads class names from the source.
 */
export const CARD_TABLE = "max-lg:block";
export const CARD_BODY = "max-lg:block";
export const CARD_ROW =
  "max-lg:grid max-lg:grid-cols-[minmax(0,1fr)_auto] max-lg:gap-x-3 max-lg:gap-y-1 max-lg:px-4 max-lg:py-2.5";
export const CARD_CELL =
  "max-lg:min-w-0 max-lg:p-0 max-lg:text-left max-lg:whitespace-normal";
export const CARD_LABELLED =
  "max-lg:before:text-xs max-lg:before:text-muted-foreground max-lg:before:content-[attr(data-label)_'_']";
