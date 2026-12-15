import { useQuery } from "@tanstack/vue-query";
import { orpc } from "@/lib/orpc";

/** Slug of the project that holds the demo agent. */
const DEMO_PROJECT_SLUG = "demo-agent";

/** True when `slug` is the demo agent project. */
export function isDemoProject(slug: string): boolean {
  return slug === DEMO_PROJECT_SLUG;
}

/** Whether the instance has a demo agent (`enabled`) and it can chat (`chat`). */
export function useDemoAgentStatus() {
  return useQuery({
    ...orpc.instance.demoAgent.get.queryOptions(),
    staleTime: 60_000,
  });
}
