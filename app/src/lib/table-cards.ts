/**
 * Classes that turn a `ui/table` into one card per row below a breakpoint and leave it a table above.
 * CSS only: the markup and the `data-testid`s are the same in both forms, so only one is rendered.
 * A cell names itself in the card with `data-label` (a CSS label, not part of the cell text).
 *
 * Two sets: `CARDS_MD` breaks below `md` (the `CARD_*` exports below are its parts); `CARDS_LG` breaks
 * below `lg`, for the trace, span and conversation lists, whose columns do not fit between `md` and `lg` (a
 * sidebar takes a third of that area). Both are written out in full, as Tailwind reads class names from the source.
 * `row`: a card with two columns, the cells placed by the table. `cell`: no padding, text wraps, left
 * aligned. `labelled`: a cell that shows its `data-label` and a space before the value ("Chunks 25"); the
 * label is CSS content, so it is not part of the cell text. `head`: the header stays for screen readers.
 * `CARDS_LG` has no `head`: the trace and span lists hide their sortable header below `lg` and sort
 * with a select there.
 */
const CARDS_MD = {
  table: "max-md:block",
  head: "max-md:sr-only",
  body: "max-md:block",
  row: "max-md:grid max-md:grid-cols-[minmax(0,1fr)_auto] max-md:gap-x-3 max-md:gap-y-1 max-md:px-4 max-md:py-2.5",
  cell: "max-md:min-w-0 max-md:p-0 max-md:text-left max-md:whitespace-normal",
  labelled:
    "max-md:before:text-xs max-md:before:text-muted-foreground max-md:before:content-[attr(data-label)_'_']",
} as const;
export const CARDS_LG = {
  table: "max-lg:block",
  body: "max-lg:block",
  row: "max-lg:grid max-lg:grid-cols-[minmax(0,1fr)_auto] max-lg:gap-x-3 max-lg:gap-y-1 max-lg:px-4 max-lg:py-2.5",
  cell: "max-lg:min-w-0 max-lg:p-0 max-lg:text-left max-lg:whitespace-normal",
  labelled:
    "max-lg:before:text-xs max-lg:before:text-muted-foreground max-lg:before:content-[attr(data-label)_'_']",
} as const;
export const {
  table: CARD_TABLE,
  head: CARD_HEAD,
  body: CARD_BODY,
  row: CARD_ROW,
  cell: CARD_CELL,
  labelled: CARD_LABELLED,
} = CARDS_MD;
/** Narrower cell padding for a table that has to share a half of a workspace with another one. */
export const TIGHT = "[&_td]:px-1.5 [&_th]:px-1.5";
