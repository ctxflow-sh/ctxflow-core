import { useEventListener } from "@vueuse/core";
import { onBeforeRouteLeave } from "vue-router";

const LEAVING = "Some of what you wrote is not saved. Leave anyway?";

/** What is typed and not saved lives on the page only: asks before the page is left or reloaded. */
export function useLeaveWarning(unsaved: () => boolean): void {
  onBeforeRouteLeave(() => !unsaved() || window.confirm(LEAVING));
  useEventListener(window, "beforeunload", (event) => {
    if (unsaved()) event.preventDefault();
  });
}
