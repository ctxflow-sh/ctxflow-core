/**
 * Sample data of the UX pass, phase 3 (Health as the environment landing, the ingest status line,
 * the new navigation, Keys inside the environment). Figures follow the spike fixture of the audit
 * (26 turns, 26 tool calls with 1 failed, 61 retrieved items with 12 stale, 6 turns without
 * retrieval, 2 of 11 documents never retrieved). The proposed contract additions are typed at the
 * top of this file; on implementation they move to `shared/`.
 */
import type { Component } from "vue";
import {
  Activity,
  BookOpen,
  FileText,
  FolderKanban,
  Gauge,
  HeartPulse,
  KeyRound,
  MessagesSquare,
  Plug,
  Radio,
  RefreshCw,
  Users,
  Wrench,
} from "@lucide/vue";
import type { AgentRef } from "#shared/agent-read";
import type {
  EnvironmentCapabilities,
  SignalId,
  SignalCapability,
} from "#shared/capabilities";
import {
  available,
  ratioOf,
  unavailable,
  type Figure,
  type LagStats,
  type Ratio,
} from "#shared/data-views";
import {
  buildCapabilities,
  type SignalSeen,
} from "#shared/signal-capabilities";
import type { ApiKeySummary } from "~~/shared/tenancy";
import { pendingRejection, type KeyRejection } from "@/lib/api-keys";
import type { StateTone } from "@/design/ux-p1";

/* ------------------------------------------------------------------ */
/* Proposed contract additions (to move to shared/ on implementation) */
/* ------------------------------------------------------------------ */

/**
 * PROPOSED `shared/environment-status.ts`: the ingest state of one environment, as the status line
 * shows it. Priority: a pending key rejection, then no data yet (with or without a key), then
 * silence, else receiving.
 */
export const INGEST_STATES = [
  "receiving",
  "silent",
  "rejected",
  "waiting",
  "no_key",
] as const;
export type IngestState = (typeof INGEST_STATES)[number];

/** PROPOSED: no event of any signal for longer than this makes an environment `silent`. */
export const SILENT_AFTER_MS = 24 * 60 * 60 * 1000;

/** PROPOSED: a pending rejection plus the key it hit, so the line can name it. */
export interface StatusRejection extends KeyRejection {
  keyId: string;
  keyName: string;
}

/**
 * PROPOSED response of `GET /api/environments/:environmentId/status`, and the `status` field of
 * every row of `GET /api/projects/:projectId/environments` (switcher dots, project page).
 */
export interface EnvironmentStatus {
  environmentId: string;
  state: IngestState;
  /** ISO 8601: newest event of any signal; null before the first one. */
  lastEventAt: string | null;
  /** Set only in `rejected`: the newest pending 401 (rules of `pendingRejection`). */
  rejection: StatusRejection | null;
  /** Agent-side signals in state `stopped` while turns keep arriving (Data received shows them). */
  stopped: { signal: SignalId; name: string; daysAgo: number }[];
  /** Keys that are not revoked. */
  activeKeys: number;
}

/** PROPOSED `GET /api/projects/:projectId/environments` row: the environment and its status. */
export interface EnvironmentRow {
  id: string;
  name: string;
  slug: string;
  status: EnvironmentStatus;
}

/** The four primary tiles of Health. */
export const HEALTH_TILES = [
  "stale",
  "missing-retrieval",
  "never-retrieved",
  "failed-tools",
] as const;
export type HealthTileId = (typeof HEALTH_TILES)[number];

/** PROPOSED: one "Needs attention" row. The server ranks them (red first) and caps the list at 5. */
export type AttentionItem =
  | {
      kind: "stale_document";
      documentRef: string;
      servedVersion: string;
      /** Null when the source was deleted. */
      currentVersion: string | null;
      turns: number;
    }
  | { kind: "failed_tool"; tool: string; calls: number; turnId: number }
  | { kind: "no_retrieval"; agent: AgentRef; turns: number }
  | { kind: "deleted_still_indexed"; documentRef: string; chunks: number }
  | { kind: "stopped_signal"; signal: SignalId; name: string; daysAgo: number };

/**
 * PROPOSED: something Health cannot measure, and the signal that would unlock it. Only what the
 * user can enable: signals this version never collects (S8, S11) stay on Data received.
 */
export interface NotMeasured {
  /** People-facing name of the figure ("Stale context"). */
  label: string;
  signal: SignalId;
  docsPath: string | null;
}

/** PROPOSED response of `GET /api/environments/:environmentId/health?from&to`. */
export interface HealthSummary {
  environmentId: string;
  range: { from: string; to: string; label: string };
  /** Each tile as numerator over denominator; `unavailable` when a signal it needs is missing. */
  tiles: Record<HealthTileId, Figure<Ratio>>;
  /** Turns per UTC day of the range, oldest first (the sparkline). */
  turnsByDay: { day: string; turns: number }[];
  /** M8: retrieved items with overlap in the answer. */
  contextUsed: Figure<Ratio>;
  /** Source to index lag (median seconds), from the index health view. */
  indexLag: Figure<Pick<LagStats, "medianS" | "p95S">>;
  /** Signals `active` over signals this version collects. */
  dataReceived: { active: number; collected: number };
  attention: AttentionItem[];
  /** Rows the cap of 5 left out. */
  moreAttention: number;
  notMeasured: NotMeasured[];
}

/* ------------------------------------------------------------------ */
/* Status derivation (the server does this; shown here as the rule)   */
/* ------------------------------------------------------------------ */

/** The status of an environment from its keys and capabilities at `nowMs`. */
export function deriveStatus(
  environmentId: string,
  keys: readonly ApiKeySummary[],
  caps: EnvironmentCapabilities,
  nowMs: number,
): EnvironmentStatus {
  const lastEventAt = newestEvent(caps.signals);
  const activeKeys = keys.filter((k) => k.revokedAt === null).length;
  const stopped = caps.signals.flatMap((s) =>
    s.state === "stopped" && s.stoppedDaysAgo !== null
      ? [{ signal: s.signal, name: s.name, daysAgo: s.stoppedDaysAgo }]
      : [],
  );
  let rejection: StatusRejection | null = null;
  for (const k of keys) {
    const r = pendingRejection(k, nowMs);
    if (r !== null && (rejection === null || r.at > rejection.at))
      rejection = { ...r, keyId: k.id, keyName: k.name };
  }
  const state: IngestState =
    rejection !== null
      ? "rejected"
      : lastEventAt === null
        ? activeKeys === 0
          ? "no_key"
          : "waiting"
        : nowMs - Date.parse(lastEventAt) > SILENT_AFTER_MS
          ? "silent"
          : "receiving";
  return { environmentId, state, lastEventAt, rejection, stopped, activeKeys };
}

function newestEvent(signals: readonly SignalCapability[]): string | null {
  let newest: string | null = null;
  for (const s of signals)
    if (s.lastSeen !== null && (newest === null || s.lastSeen > newest))
      newest = s.lastSeen;
  return newest;
}

/** Tone of each ingest state in the fixed palette (aqua is never a state). */
export const INGEST_TONE: Record<IngestState, StateTone> = {
  receiving: "ok",
  silent: "attention",
  rejected: "failed",
  waiting: "neutral",
  no_key: "neutral",
};

/* ------------------------------------------------------------------ */
/* Clock and sample                                                    */
/* ------------------------------------------------------------------ */

/** Fixed "now" of the mockups, so server and client render the same "2 min ago". */
export const MOCK_NOW = Date.parse("2026-11-25T10:00:00Z");
const minutesAgo = (m: number): string =>
  new Date(MOCK_NOW - m * 60_000).toISOString();
const daysAgo = (d: number, minutes = 0): string =>
  new Date(MOCK_NOW - d * 86_400_000 - minutes * 60_000).toISOString();

export const ORG = { id: "org_acme", name: "Acme Bank", slug: "acme-bank" };
export const ORGS = [ORG, { id: "org_lab", name: "Acme Labs", slug: "lab" }];
export const PROJECT = {
  id: "22cd2ac5-3dd1-41b1-8ac2-880588cabc86",
  name: "Support agent",
  slug: "support-agent",
};
export const OTHER_PROJECT = {
  id: "7b0e1f52-9a7c-4f0e-b1a4-0c2d5e6f7a81",
  name: "Billing bot",
  slug: "billing-bot",
};
export const ENDPOINT = "https://app.ctxflow.sh/v1/traces";

const SUPPORT: AgentRef = { id: 1, serviceName: "support-agent", name: null };

function key(
  id: string,
  name: string,
  created: string,
  extra: Partial<ApiKeySummary> = {},
): ApiKeySummary {
  return {
    id,
    name,
    prefix: `ctx_${id.slice(0, 8)}`,
    createdAt: created,
    lastUsedAt: null,
    revokedAt: null,
    lastRejectedAt: null,
    lastRejectionReason: null,
    ...extra,
  };
}

/** Production keys, one per scenario of the Keys page and of the status line. */
export const KEYS = {
  /** The key the collector uses today. */
  inUse: key("89a2c420e1", "collector-prod", daysAgo(10), {
    lastUsedAt: minutesAgo(2),
  }),
  /** A second key nobody uses yet. */
  spare: key("4e7d90b1aa", "local-debug", daysAgo(3)),
  /** Revoked, and the collector still sends it: data is dropped. */
  revokedStillSent: key("89a2c420e1", "collector-prod", daysAgo(10), {
    lastUsedAt: daysAgo(0, 50),
    revokedAt: daysAgo(0, 45),
    lastRejectedAt: minutesAgo(5),
    lastRejectionReason: "revoked",
  }),
  /** The replacement created by Rotate, before the collector picks it up. */
  rotated: key("623d7632f0", "collector-prod-2", minutesAgo(1)),
  /** Revoked long ago, quiet. */
  oldRevoked: key("1c09ab77de", "collector-old", daysAgo(40), {
    lastUsedAt: daysAgo(31),
    revokedAt: daysAgo(30),
  }),
} as const;

function seen(
  signal: SignalId,
  first: string,
  last: string,
  coverage?: [number, number],
): SignalSeen {
  return {
    signal,
    firstSeen: new Date(first),
    lastSeen: new Date(last),
    num: coverage?.[0] ?? null,
    den: coverage?.[1] ?? null,
  };
}

const FIRST = daysAgo(10);
/** Every agent-side signal plus both observers, last event `last`. */
function fullCaps(last: string, observers = true): EnvironmentCapabilities {
  return buildCapabilities(PROJECT.id, [
    seen("S1", FIRST, last, [26, 26]),
    seen("S2", FIRST, last, [26, 28]),
    seen("S3", FIRST, last),
    seen("S4", FIRST, last, [21, 21]),
    seen("S5", FIRST, last, [74, 74]),
    seen("S6", FIRST, last, [61, 61]),
    seen("S7", FIRST, last, [18, 18]),
    ...(observers
      ? [
          seen(
            "S9",
            FIRST,
            new Date(Date.parse(last) - 40 * 60_000).toISOString(),
          ),
          seen(
            "S10",
            FIRST,
            new Date(Date.parse(last) - 90 * 60_000).toISOString(),
          ),
        ]
      : []),
  ]);
}

/** Receiving, with S7 usage stopped 9 days before the last turn (a "stopped" row). */
const CAPS_STOPPED_USAGE = buildCapabilities(PROJECT.id, [
  seen("S1", FIRST, minutesAgo(2), [26, 26]),
  seen("S2", FIRST, minutesAgo(2), [26, 28]),
  seen("S3", FIRST, minutesAgo(2)),
  seen("S4", FIRST, minutesAgo(2), [21, 21]),
  seen("S5", FIRST, minutesAgo(2), [74, 74]),
  seen("S6", FIRST, minutesAgo(2), [61, 61]),
  seen("S7", FIRST, daysAgo(9), [18, 18]),
  seen("S9", FIRST, minutesAgo(40)),
  seen("S10", FIRST, minutesAgo(90)),
]);

/* ------------------------------------------------------------------ */
/* Health scenarios                                                    */
/* ------------------------------------------------------------------ */

export const HEALTH_SCENARIOS = [
  "issues",
  "healthy",
  "waiting",
  "rejected",
  "silent",
  "partial",
] as const;
export type HealthScenario = (typeof HEALTH_SCENARIOS)[number];

export interface Scenario {
  status: EnvironmentStatus;
  caps: EnvironmentCapabilities;
  keys: ApiKeySummary[];
  /** Null while there is no data (waiting). */
  health: HealthSummary | null;
}

const RANGE = {
  from: "2026-11-18T00:00:00Z",
  to: "2026-11-25T10:00:00Z",
  label: "7 d",
};
const TURNS_BY_DAY = [2, 3, 5, 2, 4, 6, 4].map((turns, i) => ({
  day: `2026-11-${String(19 + i).padStart(2, "0")}`,
  turns,
}));
const GUIDE_S9 = "/docs/signals#s9";
const GUIDE_S10 = "/docs/signals#s10";

const ISSUES_ATTENTION: AttentionItem[] = [
  { kind: "failed_tool", tool: "crm.lookup_customer", calls: 1, turnId: 32 },
  {
    kind: "stale_document",
    documentRef: "politicas/vacaciones",
    servedVersion: "v1",
    currentVersion: "v3",
    turns: 5,
  },
  {
    kind: "stale_document",
    documentRef: "tarifas/2024",
    servedVersion: "v2",
    currentVersion: null,
    turns: 3,
  },
  { kind: "no_retrieval", agent: SUPPORT, turns: 6 },
  { kind: "deleted_still_indexed", documentRef: "tarifas/2024", chunks: 14 },
];

function summary(
  overrides: Partial<HealthSummary> & Pick<HealthSummary, "tiles">,
): HealthSummary {
  return {
    environmentId: PROJECT.id,
    range: RANGE,
    turnsByDay: TURNS_BY_DAY,
    contextUsed: available(ratioOf(9, 61)),
    indexLag: available({ medianS: 240, p95S: 900 }),
    dataReceived: { active: 9, collected: 9 },
    attention: [],
    moreAttention: 0,
    notMeasured: [],
    ...overrides,
  };
}

const ISSUE_TILES: Record<HealthTileId, Figure<Ratio>> = {
  stale: available(ratioOf(12, 61)),
  "missing-retrieval": available(ratioOf(6, 26)),
  "never-retrieved": available(ratioOf(2, 11)),
  "failed-tools": available(ratioOf(1, 26)),
};

const NO_S10 = "Needs the source observer";
const NO_S9 = "Needs the index observer";

function scenario(
  keys: ApiKeySummary[],
  caps: EnvironmentCapabilities,
  health: HealthSummary | null,
): Scenario {
  return {
    status: deriveStatus(PROJECT.id, keys, caps, MOCK_NOW),
    caps,
    keys,
    health,
  };
}

/** The six states Health is reviewed in. */
export const SCENARIOS: Record<HealthScenario, Scenario> = {
  issues: scenario(
    [KEYS.inUse, KEYS.spare],
    fullCaps(minutesAgo(2)),
    summary({
      tiles: ISSUE_TILES,
      attention: ISSUES_ATTENTION,
      moreAttention: 2,
    }),
  ),
  healthy: scenario(
    [KEYS.inUse],
    fullCaps(minutesAgo(2)),
    summary({
      tiles: {
        stale: available(ratioOf(0, 58)),
        "missing-retrieval": available(ratioOf(0, 26)),
        "never-retrieved": available(ratioOf(0, 11)),
        "failed-tools": available(ratioOf(0, 26)),
      },
      contextUsed: available(ratioOf(41, 58)),
    }),
  ),
  waiting: scenario([KEYS.rotated], buildCapabilities(PROJECT.id, []), null),
  rejected: scenario(
    [KEYS.revokedStillSent, KEYS.rotated],
    fullCaps(daysAgo(0, 50)),
    summary({ tiles: ISSUE_TILES, attention: ISSUES_ATTENTION.slice(0, 3) }),
  ),
  silent: scenario(
    [{ ...KEYS.inUse, lastUsedAt: daysAgo(7, 12) }],
    fullCaps(daysAgo(7, 12)),
    summary({ tiles: ISSUE_TILES, attention: ISSUES_ATTENTION.slice(0, 3) }),
  ),
  partial: scenario(
    [KEYS.inUse],
    fullCaps(minutesAgo(2), false),
    summary({
      tiles: {
        stale: unavailable(NO_S10, "source.version events", GUIDE_S10),
        "missing-retrieval": available(ratioOf(6, 26)),
        "never-retrieved": unavailable(NO_S9, "index.change events", GUIDE_S9),
        "failed-tools": available(ratioOf(1, 26)),
      },
      indexLag: unavailable(NO_S9, "index.change events", GUIDE_S9),
      dataReceived: { active: 7, collected: 9 },
      attention: [ISSUES_ATTENTION[0], ISSUES_ATTENTION[3]].filter(
        (a): a is AttentionItem => a !== undefined,
      ),
      notMeasured: [
        { label: "Stale context", signal: "S10", docsPath: GUIDE_S10 },
        { label: "Never retrieved", signal: "S9", docsPath: GUIDE_S9 },
        { label: "Index lag", signal: "S9", docsPath: GUIDE_S9 },
      ],
    }),
  ),
};

/** Scenario of `?state=`; `issues` when absent or unknown. */
export function scenarioOf(value: string): HealthScenario {
  return HEALTH_SCENARIOS.find((s) => s === value) ?? "issues";
}

/* ------------------------------------------------------------------ */
/* Shell: environments, switcher, navigation                           */
/* ------------------------------------------------------------------ */

const statusOf = (
  environmentId: string,
  keys: ApiKeySummary[],
  caps: EnvironmentCapabilities,
): EnvironmentStatus => deriveStatus(environmentId, keys, caps, MOCK_NOW);

/** Environments of the sample project, as the proposed environments list returns them. */
export const ENVIRONMENTS: EnvironmentRow[] = [
  {
    id: "c0956942-668b-4509-be3f-c01adcdbb313",
    name: "Production",
    slug: "prod",
    status: statusOf(
      "c0956942-668b-4509-be3f-c01adcdbb313",
      [KEYS.inUse],
      fullCaps(minutesAgo(2)),
    ),
  },
  {
    id: "08dae349-1ee1-4a18-8dea-c65179cca9f7",
    name: "Staging",
    slug: "staging",
    status: statusOf(
      "08dae349-1ee1-4a18-8dea-c65179cca9f7",
      [
        key("b71f02c3d4", "collector-staging", daysAgo(20), {
          lastUsedAt: daysAgo(7, 30),
        }),
      ],
      fullCaps(daysAgo(7, 30)),
    ),
  },
  {
    id: "dbbe5525-48c9-4e97-9098-a93346a134a1",
    name: "Development",
    slug: "dev",
    status: statusOf(
      "dbbe5525-48c9-4e97-9098-a93346a134a1",
      [],
      buildCapabilities("dev", []),
    ),
  },
];

/** The Production row with the status of a shell scenario. */
export function withStatus(status: EnvironmentStatus): EnvironmentRow[] {
  return ENVIRONMENTS.map((e, i) => (i === 0 ? { ...e, status } : e));
}

export const SHELL_SCENARIOS = [
  "receiving",
  "silent",
  "rejected",
  "stopped",
] as const;
export type ShellScenario = (typeof SHELL_SCENARIOS)[number];

/** Data received page and status line of each shell scenario. */
export const SHELL: Record<
  ShellScenario,
  { status: EnvironmentStatus; caps: EnvironmentCapabilities }
> = {
  receiving: {
    status: SCENARIOS.issues.status,
    caps: SCENARIOS.issues.caps,
  },
  silent: { status: SCENARIOS.silent.status, caps: SCENARIOS.silent.caps },
  rejected: {
    status: SCENARIOS.rejected.status,
    caps: SCENARIOS.rejected.caps,
  },
  stopped: {
    status: statusOf(PROJECT.id, [KEYS.inUse], CAPS_STOPPED_USAGE),
    caps: CAPS_STOPPED_USAGE,
  },
};

/** One entry of the proposed sidebar. `segment` is the path segment of the real route. */
export interface ShellNavItem {
  id: string;
  segment: string;
  label: string;
  icon: Component;
  /** Where the mockup links (the design page of the view). */
  mock: string;
}

/**
 * PROPOSED `ENVIRONMENT_NAV` (app/lib/nav.ts) in groups. Health is the environment root (no
 * segment), which also fixes the 404 of the Adapters back-link.
 */
export const SHELL_NAV: { label: string | null; items: ShellNavItem[] }[] = [
  {
    label: null,
    items: [
      {
        id: "health",
        segment: "",
        label: "Health",
        icon: HeartPulse,
        mock: "/design/ux-health",
      },
      {
        id: "conversations",
        segment: "conversations",
        label: "Conversations",
        icon: MessagesSquare,
        mock: "/design/ux-conversations",
      },
      {
        id: "tools",
        segment: "tools",
        label: "Tools",
        icon: Wrench,
        mock: "/design/actions",
      },
      {
        id: "usage",
        segment: "usage",
        label: "Usage",
        icon: Gauge,
        mock: "/design/ux-usage",
      },
    ],
  },
  {
    label: "Knowledge",
    items: [
      {
        id: "documents",
        segment: "documents",
        label: "Documents",
        icon: FileText,
        mock: "/design/catalog",
      },
      {
        id: "sources",
        segment: "sources",
        label: "Sources",
        icon: RefreshCw,
        mock: "/design/sources",
      },
      {
        id: "index",
        segment: "index-health",
        label: "Index",
        icon: Activity,
        mock: "/design/index-health",
      },
    ],
  },
  {
    label: "Setup",
    items: [
      {
        id: "data-received",
        segment: "data-received",
        label: "Data received",
        icon: Radio,
        mock: "/design/ux-shell",
      },
      {
        id: "keys",
        segment: "keys",
        label: "Keys",
        icon: KeyRound,
        mock: "/design/ux-keys",
      },
      {
        id: "adapters",
        segment: "adapters",
        label: "Adapters",
        icon: Plug,
        mock: "/design/adapters",
      },
    ],
  },
];

/** Organization links of the sidebar footer. */
export const SHELL_FOOTER: ShellNavItem[] = [
  {
    id: "members",
    segment: "/members",
    label: "Members",
    icon: Users,
    mock: "/design/ux-shell",
  },
  {
    id: "projects",
    segment: "/projects",
    label: "Projects",
    icon: FolderKanban,
    mock: "/design/ux-keys?state=project",
  },
  {
    id: "docs",
    segment: "/docs",
    label: "Docs",
    icon: BookOpen,
    mock: "/docs",
  },
];

/* ------------------------------------------------------------------ */
/* Keys inside the environment (M9)                                    */
/* ------------------------------------------------------------------ */

/**
 * PROPOSED: `ApiKeySummary` gains `replacedById`, set by `POST .../api-keys/:keyId/rotate` (creates
 * the new key, returns it once as `CreatedApiKey`, and links the old one to it).
 */
export interface ApiKeyRow extends ApiKeySummary {
  replacedById: string | null;
}

const row = (
  k: ApiKeySummary,
  replacedById: string | null = null,
): ApiKeyRow => ({
  ...k,
  replacedById,
});

export const KEYS_SCENARIOS = [
  "keys",
  "rejected",
  "rotate",
  "rotate-copy",
  "rotated",
  "project",
  "first-run",
  "first-key",
] as const;
export type KeysScenario = (typeof KEYS_SCENARIOS)[number];

/** Keys of Production in each state of the Keys page. */
export const KEY_LISTS: Record<"keys" | "rejected" | "rotated", ApiKeyRow[]> = {
  keys: [row(KEYS.inUse), row(KEYS.spare), row(KEYS.oldRevoked)],
  rejected: [
    row(KEYS.rotated),
    row(KEYS.revokedStillSent),
    row(KEYS.oldRevoked),
  ],
  rotated: [
    row(KEYS.rotated),
    row(KEYS.inUse, KEYS.rotated.id),
    row(KEYS.oldRevoked),
  ],
};

/** The secret of the rotated key, shown once (fake). */
export const NEW_SECRET =
  "ctx_623d7632f0.Q2h9vXkR7mWqT4pLs8aZ0bN3cYe6uJfH1gDiKoMw";
