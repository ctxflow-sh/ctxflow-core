import { useEventListener } from "@vueuse/core";

/** Layers that own the Escape key while they are open (a dialog, a menu, a list, a popover): the page leaves it to them. */
const LAYER =
  '[role="dialog"], [role="menu"], [role="listbox"], [data-reka-popper-content-wrapper]';
/** Fields where Escape belongs to the field. */
const EDITABLE =
  'input, textarea, select, [contenteditable=""], [contenteditable="true"]';

/** Calls `handler` on Escape, unless the key was used already or comes from an open layer or an editable field. */
export function usePageEscape(handler: () => void): void {
  useEventListener(document, "keydown", (e: KeyboardEvent) => {
    if (e.key !== "Escape" || e.defaultPrevented) return;
    if (
      e.target instanceof Element &&
      e.target.closest(`${LAYER}, ${EDITABLE}`) !== null
    ) {
      return;
    }
    handler();
  });
}
