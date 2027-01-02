/**
 * Navigation of the environment-scoped views. Every view lives at
 * `/projects/:projectId/environments/:environmentId/<segment>` (Health is the environment root,
 * with no segment). This list feeds the sidebar and the project page: a new environment view adds
 * its entry here (and its page under `app/pages/projects/[id]/environments/[environmentId]/`).
 */
import type { Component } from "vue";
import {
  Activity,
  ArrowLeftRight,
  Bell,
  BellRing,
  BookOpen,
  CircleDollarSign,
  ClipboardCheck,
  Database,
  FileText,
  FolderKanban,
  History,
  Gauge,
  HeartPulse,
  KeyRound,
  Link2,
  ListTree,
  MessageCircle,
  MessagesSquare,
  NotebookPen,
  Radio,
  RefreshCw,
  ShieldCheck,
  Settings,
  SlidersHorizontal,
  UserRound,
  UserX,
  Users,
  Workflow,
  Wrench,
} from "@lucide/vue";
import type { Permissions } from "#shared/access";
import { DOCS } from "#shared/docs";

interface EnvironmentNavItem {
  /** Stable id: the sidebar marks exactly one item active, by id. */
  id: string;
  /** Last path segment of the view; empty for Health, the environment root. */
  segment: string;
  label: string;
  icon: Component;
  /** A page of the project, not a view of the environment: it takes the environment as a query. */
  ofProject?: boolean;
}

export interface EnvironmentNavGroup {
  /** Null for the first group, which has no heading. */
  label: string | null;
  /** Shown as a disclosure: open by default; the sidebar keeps the user's choice in this browser. */
  collapsible?: boolean;
  items: readonly EnvironmentNavItem[];
}

export const ENVIRONMENT_NAV_GROUPS: readonly EnvironmentNavGroup[] = [
  {
    label: null,
    items: [
      { id: "health", segment: "", label: "Overview", icon: HeartPulse },
      {
        id: "data-received",
        segment: "data-received",
        label: "Data received",
        icon: Radio,
      },
      {
        id: "conversations",
        segment: "conversations",
        label: "Conversations",
        icon: MessagesSquare,
      },
      {
        id: "pipelines",
        segment: "pipelines",
        label: "Pipelines",
        icon: Workflow,
      },
      { id: "traces", segment: "traces", label: "Traces", icon: ListTree },
      { id: "ledger", segment: "ledger", label: "Ledger", icon: Link2 },
      { id: "tools", segment: "tools", label: "Tools", icon: Wrench },
      {
        id: "app-calls",
        segment: "app-calls",
        label: "App calls",
        icon: ArrowLeftRight,
      },
      {
        id: "usage",
        segment: "usage",
        label: "Context quality",
        icon: Gauge,
      },
      { id: "evals", segment: "evals", label: "Evals", icon: ClipboardCheck },
      {
        id: "prompts",
        segment: "prompts",
        label: "Prompts",
        icon: NotebookPen,
      },
      {
        id: "alerts",
        segment: "alerts",
        label: "Alerts",
        icon: BellRing,
        ofProject: true,
      },
    ],
  },
  {
    label: "Knowledge",
    collapsible: true,
    items: [
      {
        id: "documents",
        segment: "documents",
        label: "Documents",
        icon: FileText,
      },
      { id: "records", segment: "records", label: "Records", icon: Database },
      { id: "sources", segment: "sources", label: "Sources", icon: RefreshCw },
      // Segment `index-health`, not `index`: it keeps the URL of existing links.
      { id: "index", segment: "index-health", label: "Index", icon: Activity },
    ],
  },
];

/** Settings of the environment (keys included): listed in the user menu, not in the sidebar. */
export const ENVIRONMENT_SETTINGS_NAV: EnvironmentNavItem = {
  id: "settings",
  segment: "settings",
  label: "Environment",
  icon: SlidersHorizontal,
};

/** Every view of an environment, flat (project page links, active-item lookup). */
const ENVIRONMENT_NAV: readonly EnvironmentNavItem[] = [
  ...ENVIRONMENT_NAV_GROUPS.flatMap((g) => g.items),
  ENVIRONMENT_SETTINGS_NAV,
];

interface ProjectNavItem {
  id: string;
  /** Last path segment of the page: `/projects/:projectId/<segment>`. */
  segment: string;
  label: string;
  icon: Component;
  /** Listed only for a role that allows this. */
  permission: Permissions;
}

/** Pages of a project that are not an environment view, listed in the sidebar. */
export const PROJECT_NAV: readonly ProjectNavItem[] = [
  {
    id: "end-users",
    segment: "end-users",
    label: "End-user data",
    icon: UserX,
    permission: { project: ["erase"] },
  },
];

/** Evaluation settings of the project: listed in the user menu, next to the environment settings. */
export const EVALS_SETTINGS_NAV: ProjectNavItem = {
  id: "evals-settings",
  segment: "settings/evals",
  label: "Evals",
  icon: ClipboardCheck,
  permission: { llmConnection: ["read"] },
};

/** Model prices of the project: listed in the user menu, after the evals settings. */
export const MODEL_PRICES_SETTINGS_NAV: ProjectNavItem = {
  id: "model-prices-settings",
  segment: "settings/model-prices",
  label: "Model prices",
  icon: CircleDollarSign,
  permission: { modelPrice: ["read"] },
};

/** The settings of a project, in the order of the user menu. */
export const PROJECT_SETTINGS_NAV: readonly ProjectNavItem[] = [
  EVALS_SETTINGS_NAV,
  MODEL_PRICES_SETTINGS_NAV,
];

/** Every page of a project that the sidebar can mark. */
const PROJECT_PAGES: readonly ProjectNavItem[] = [
  ...PROJECT_NAV,
  ...PROJECT_SETTINGS_NAV,
];

/** Path of a project page. */
export function projectPath(projectId: string, segment: string): string {
  return `/projects/${encodeURIComponent(projectId)}/${segment}`;
}

export interface LinkNavItem {
  id: string;
  href: string;
  label: string;
  icon: Component;
  /** Only a role that holds it sees the entry; every role without it. */
  permission?: Permissions;
}

/** Organization pages, in the menu of the organization switcher. */
export const ORGANIZATION_NAV: readonly LinkNavItem[] = [
  {
    id: "organization",
    href: "/organization",
    label: "Organization settings",
    icon: Settings,
  },
  { id: "members", href: "/members", label: "Members", icon: Users },
  {
    id: "credentials",
    href: "/credentials",
    label: "Credentials",
    icon: KeyRound,
  },
  {
    id: "audit",
    href: "/organization/audit",
    label: "Audit log",
    icon: History,
    permission: { auditLog: ["read"] },
  },
  {
    id: "projects",
    href: "/projects",
    label: "All projects",
    icon: FolderKanban,
  },
  {
    id: "license",
    href: "/license",
    label: "License",
    icon: ShieldCheck,
  },
];

/** The chat demo (`/demo`), listed in the sidebar only when the demo agent can chat. */
export const DEMO_NAV: LinkNavItem = {
  id: "demo",
  href: "/demo",
  label: "Chat demo",
  icon: MessageCircle,
};

/** Account links, in the user menus. */
export const ACCOUNT_NAV: readonly LinkNavItem[] = [
  { id: "account", href: "/account", label: "Account", icon: UserRound },
  {
    id: "notifications",
    href: "/notifications",
    label: "Notifications",
    icon: Bell,
  },
  { id: "docs", href: DOCS.home, label: "Docs", icon: BookOpen },
];

/** Path of an environment (or of one of its views, with `segment`). */
export function environmentPath(
  projectId: string,
  environmentId: string,
  segment?: string,
): string {
  const base = `/projects/${encodeURIComponent(projectId)}/environments/${encodeURIComponent(environmentId)}`;
  return segment === undefined || segment === "" ? base : `${base}/${segment}`;
}

/** The link of a view in the environment menu. */
export function environmentNavHref(
  item: EnvironmentNavItem,
  projectId: string,
  environmentId: string,
): string {
  if (item.ofProject)
    return `${projectPath(projectId, item.segment)}?environment=${encodeURIComponent(environmentId)}`;
  return environmentPath(projectId, environmentId, item.segment);
}

/** Where the API keys of an environment are managed: the Keys section of its settings. */
export function environmentKeysPath(
  projectId: string,
  environmentId: string,
): string {
  return `${environmentPath(projectId, environmentId, "settings")}#keys`;
}

/**
 * The one active item of the sidebar for `path`: the environment view whose segment it is under,
 * else the project page (End-user data, settings of the project), else the organization, account or demo page, else "projects"
 * (the list and the project pages), else null. Turns belong to Conversations, unless the page says
 * otherwise with `override` (the turn of a pipeline step belongs to Pipelines).
 */
export function activeNavId(
  path: string,
  override: string | null = null,
): string | null {
  const match = /^\/projects\/[^/]+\/environments\/[^/]+(?:\/([^/]+))?/.exec(
    path,
  );
  if (match !== null) {
    const segment = match[1] ?? "";
    if (segment === "turns") return override ?? "conversations";
    return ENVIRONMENT_NAV.find((i) => i.segment === segment)?.id ?? null;
  }
  const projectPage = /^\/projects\/[^/]+\/(.+?)\/?$/.exec(path)?.[1];
  // A page with tabs has an address for each, under its own.
  const projectItem = PROJECT_PAGES.find(
    (i) =>
      projectPage === i.segment || projectPage?.startsWith(`${i.segment}/`),
  );
  if (projectItem !== undefined) return projectItem.id;
  // The alerts page is listed with the views of the environment.
  if (projectPage === "alerts" || projectPage?.startsWith("alerts/"))
    return "alerts";
  if (path === "/organization") return "organization";
  if (path === "/organization/audit") return "audit";
  if (path === "/account") return "account";
  if (path === "/demo") return "demo";
  if (path === "/credentials") return "credentials";
  if (path === "/license" || path.startsWith("/license/")) return "license";
  if (path === "/members" || path.startsWith("/members/")) return "members";
  if (path === "/" || path === "/projects" || path.startsWith("/projects/"))
    return "projects";
  return null;
}
