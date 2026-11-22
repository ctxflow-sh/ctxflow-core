import type { RouteLocationRaw } from "vue-router";
import {
  DESIGN_STATES,
  capabilitiesFor,
  type DesignState,
} from "@/design/fixtures";

/** Scenario of a design page, read from `?state=full|unavailable|empty|waiting` (default `full`). */
export function useDesignState() {
  const route = useRoute();
  const state = computed<DesignState>(
    () => DESIGN_STATES.find((s) => s === route.query.state) ?? "full",
  );
  const caps = computed(() => capabilitiesFor(state.value));
  /** Link to another design page that keeps the scenario. */
  function to(path: string): RouteLocationRaw {
    return {
      path,
      query: state.value === "full" ? {} : { state: state.value },
    };
  }
  return { state, caps, to };
}
