/**
 * Navigation of the environment-scoped views. Every view lives at
 * `/projects/:projectId/environments/:environmentId/<segment>`. This list feeds the sidebar and the
 * project page: a new environment view adds its entry here (and its page under
 * `app/pages/projects/[id]/environments/[environmentId]/`).
 */
import type { Component } from "vue";
import {
  Activity,
  Gauge,
  Library,
  MessagesSquare,
  Plug,
  Radio,
  RefreshCw,
  Wrench,
} from "@lucide/vue";

export interface EnvironmentNavItem {
  /** Last path segment of the view. */
  segment: string;
  label: string;
  icon: Component;
}

export const ENVIRONMENT_NAV: readonly EnvironmentNavItem[] = [
  { segment: "conversations", label: "Conversations", icon: MessagesSquare },
  { segment: "actions", label: "Actions", icon: Wrench },
  { segment: "catalog", label: "Catalog", icon: Library },
  { segment: "usage", label: "Usage", icon: Gauge },
  // Segment `index-health`, not `index`: a Nuxt page named `index` is the route of the parent.
  { segment: "index-health", label: "Index", icon: Activity },
  { segment: "sources", label: "Sources", icon: RefreshCw },
  { segment: "signals", label: "Signals", icon: Radio },
  { segment: "adapters", label: "Adapters", icon: Plug },
];

/** Path of an environment (or of one of its views, with `segment`). */
export function environmentPath(
  projectId: string,
  environmentId: string,
  segment?: string,
): string {
  const base = `/projects/${encodeURIComponent(projectId)}/environments/${encodeURIComponent(environmentId)}`;
  return segment === undefined ? base : `${base}/${segment}`;
}
