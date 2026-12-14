import { useRoute } from "vue-router";
import { environmentPath } from "@/lib/nav";
import type { PathOf } from "@/lib/trace-links";

/** Path of a view of the environment in the route (for components that sit under the environment pages). */
export function useEnvPathOf(): PathOf {
  const route = useRoute();
  return (segment) =>
    environmentPath(
      String(route.params.id),
      String(route.params.environmentId),
      segment,
    );
}
