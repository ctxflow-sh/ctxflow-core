/**
 * Classes that turn a `ui/table` into one card per row below `md` and leave it a table from `md`.
 * CSS only: the markup and the `data-testid`s are the same in both forms, so only one is rendered.
 * A cell names itself in the card with `data-label` (a CSS label, not part of the cell text).
 */
export const CARD_TABLE = "max-md:block";
export const CARD_HEAD = "max-md:sr-only";
export const CARD_BODY = "max-md:block";
/** A row: a card with two columns, the cells placed by the table. */
export const CARD_ROW =
  "max-md:grid max-md:grid-cols-[minmax(0,1fr)_auto] max-md:gap-x-3 max-md:gap-y-1 max-md:px-4 max-md:py-2.5";
/** A cell: no padding, text wraps, left aligned. */
export const CARD_CELL =
  "max-md:min-w-0 max-md:p-0 max-md:text-left max-md:whitespace-normal";
/**
 * A cell that shows its `data-label` and a space before the value ("Chunks 25"). The label is CSS
 * content, so it is not part of the cell text. The header stays for screen readers.
 */
export const CARD_LABELLED =
  "max-md:before:text-xs max-md:before:text-muted-foreground max-md:before:content-[attr(data-label)_'_']";
/** Narrower cell padding for a table that has to share a half of a workspace with another one. */
export const TIGHT = "[&_td]:px-1.5 [&_th]:px-1.5";
