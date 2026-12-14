import { ref } from "vue";

const busy = ref<number | null>(null);

/** The page that shows the loading bar now (null: no bar). A page that goes away clears only its own. */
export function useViewBusy() {
  return busy;
}
