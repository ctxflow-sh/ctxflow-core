import { ref } from "vue";

/** The lineage graph signatures whose entrance animation already played (ids of nodes only, no data). */
const played = ref<string[]>([]);

/** Shared by every lineage graph on screen, so the same data does not animate again (turn tabs, closing and reopening). */
export function useLineagePlayed() {
  return played;
}
