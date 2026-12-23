import { useEventListener } from "@vueuse/core";
import { ref } from "vue";
import { onBeforeRouteLeave, onBeforeRouteUpdate } from "vue-router";

/**
 * Guards text that is not saved. While `dirty`, leaving the page asks first (`asking` holds the question open until
 * `answer`), and closing or reloading the tab gets the browser's own warning. `confirm` asks the same before an action
 * of the page that would drop the text; it resolves true when there is nothing to lose or the person discards it.
 */
export function useUnsavedChanges() {
  const dirty = ref(false);
  const asking = ref(false);
  let settle: ((discard: boolean) => void) | null = null;

  function answer(discard: boolean): void {
    asking.value = false;
    if (discard) dirty.value = false;
    settle?.(discard);
    settle = null;
  }
  function confirm(): Promise<boolean> {
    if (!dirty.value) return Promise.resolve(true);
    settle?.(false);
    asking.value = true;
    return new Promise((resolve) => (settle = resolve));
  }

  onBeforeRouteLeave(confirm);
  onBeforeRouteUpdate((to, from) => to.path === from.path || confirm());
  useEventListener(window, "beforeunload", (event) => {
    if (dirty.value) event.preventDefault();
  });

  return { dirty, asking, confirm, answer };
}
