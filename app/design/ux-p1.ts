/**
 * Sample data of the UX pass, phase 1 (Usage on the M13 card pattern, Conversations with an
 * Issues filter). Figures follow the spike fixture of the audit (12 conversations, 61 retrieved
 * items, 12 stale, 52 with no overlap, 6 turns without retrieval, 1 failed tool call).
 */
import type { Component } from "vue";
import { CircleDashed, FileClock, SearchX, WrenchOff } from "@lucide/vue";
import type { AgentRef, ConversationSummary } from "#shared/agent-read";
import type { C6Coverage } from "#shared/lineage";
import {
  METRIC_CATALOG,
  METRIC_IDS,
  type EnvironmentMetrics,
  type MetricId,
  type MetricResult,
} from "#shared/metrics";
import {
  OMISSION_CATALOG,
  OMISSION_KINDS,
  type OmissionKind,
  type OmissionSummary,
} from "#shared/omissions";

/* ------------------------------------------------------------------ */
/* Proposed contract additions (to move to shared/ on implementation) */
/* ------------------------------------------------------------------ */

/**
 * PROPOSED for `shared/agent-read.ts`: omissions of one conversation by kind. Null for a kind the
 * environment cannot compute (the same kinds as `omissionKindsUnavailable`).
 */
export type OmissionCounts = Record<OmissionKind, number | null>;

/** PROPOSED: `ConversationSummary` gains `omissionsByKind`; `omissions` stays for compatibility. */
export interface ConversationRow extends ConversationSummary {
  omissionsByKind: OmissionCounts;
}

/**
 * PROPOSED for `GET .../conversations/issue-counts`: conversations of the filtered slice with at
 * least one omission of each kind (same filters as the list, without `kind`).
 */
export type IssueCounts = Record<OmissionKind, number | null>;

/* ------------------------------------------------------------------ */
/* Issues: the people-facing name of each omission kind               */
/* ------------------------------------------------------------------ */

/** URL value of the Issues filter (`?issue=stale`); the API takes the omission kind. */
export const ISSUE_SLUGS = [
  "stale",
  "missing-retrieval",
  "failed-tool",
  "unused",
] as const;
export type IssueSlug = (typeof ISSUE_SLUGS)[number];

/**
 * Fixed state palette: green ok, amber attention, red failed, grey not an issue or not measured.
 * Aqua is never a state: it marks links and actions only.
 */
export type StateTone = "ok" | "attention" | "failed" | "neutral";

export interface IssueSpec {
  slug: IssueSlug;
  kind: OmissionKind;
  /** Chip and row name: 2-3 plain words, never a code. */
  label: string;
  icon: Component;
  tone: Exclude<StateTone, "ok">;
  /** False for "Unused context": shown, never counted as an issue nor badged by default. */
  actionable: boolean;
  /** One sentence for the (i) popover. */
  info: string;
}

export const ISSUES: Record<IssueSlug, IssueSpec> = {
  stale: {
    slug: "stale",
    kind: "stale_context",
    label: "Stale context",
    icon: FileClock,
    tone: "attention",
    actionable: true,
    info: "The agent got a chunk whose source had changed or was deleted when it was retrieved.",
  },
  "missing-retrieval": {
    slug: "missing-retrieval",
    kind: "no_retrieval",
    label: "Missing retrieval",
    icon: SearchX,
    tone: "attention",
    actionable: true,
    info: "The agent answered a turn without retrieving any context.",
  },
  "failed-tool": {
    slug: "failed-tool",
    kind: "tool_failed",
    label: "Failed tool",
    icon: WrenchOff,
    tone: "failed",
    actionable: true,
    info: "A tool call of the turn ended with an error.",
  },
  unused: {
    slug: "unused",
    kind: "context_ignored",
    label: "Unused context",
    icon: CircleDashed,
    tone: "neutral",
    actionable: false,
    info: "Retrieved text with no overlap in the answer. A hint, not proof that the agent ignored it.",
  },
};

/** Issue specs in display order. */
export const ISSUE_LIST: IssueSpec[] = ISSUE_SLUGS.map((s) => ISSUES[s]);

/** Text colour of a tone. */
export const TONE_TEXT: Record<StateTone, string> = {
  ok: "text-success",
  attention: "text-warning",
  failed: "text-destructive",
  neutral: "text-muted-foreground",
};

/** Bar colour of a tone. */
export const TONE_BAR: Record<StateTone, string> = {
  ok: "bg-success",
  attention: "bg-warning",
  failed: "bg-destructive",
  neutral: "bg-muted-foreground/60",
};

/** The slug of a `?issue=` value; null when absent or unknown (an unknown value is ignored). */
export function issueSlugOf(value: unknown): IssueSlug | null {
  return ISSUE_SLUGS.find((s) => s === value) ?? null;
}

/* ------------------------------------------------------------------ */
/* Sample data                                                        */
/* ------------------------------------------------------------------ */

const SUPPORT: AgentRef = {
  id: 1,
  serviceName: "support-agent",
  name: "Support agent",
};
const BILLING: AgentRef = {
  id: 2,
  serviceName: "billing-triage",
  name: "Billing triage",
};
export const UX_AGENTS: AgentRef[] = [SUPPORT, BILLING];

/** Documents each sample conversation retrieved, for the `?document=` drill-down from Documents. */
export const DOCUMENTS_OF: Record<number, string[]> = {};

/** `[stale, missing retrieval, failed tool, unused]` per conversation. */
type Counts = [number, number, number, number];

function row(
  id: number,
  key: string,
  agent: AgentRef,
  user: string | null,
  last: string,
  turns: number,
  tools: number,
  [stale, noRetrieval, failed, unused]: Counts,
  documents: string[],
): ConversationRow {
  DOCUMENTS_OF[id] = documents;
  return {
    id,
    key,
    agent,
    principalRef: user,
    firstSeen: last.replace(/T(\d\d):(\d\d)/, (_m, h: string, m: string) => {
      const minutes = Math.max(0, Number(h) * 60 + Number(m) - turns * 2);
      return `T${String(Math.floor(minutes / 60)).padStart(2, "0")}:${String(minutes % 60).padStart(2, "0")}`;
    }),
    lastSeen: last,
    turnCount: turns,
    toolCalls: tools,
    failedToolCalls: failed,
    omissions: stale + noRetrieval + failed + unused,
    omissionKindsUnavailable: [],
    omissionsByKind: {
      stale_context: stale,
      no_retrieval: noRetrieval,
      tool_failed: failed,
      context_ignored: unused,
    },
  };
}

const VACACIONES = "politicas/vacaciones";
const VIAJES = "politicas/viajes-y-gastos";
const TELETRABAJO = "politicas/teletrabajo";
const FORMACION = "rrhh/formacion";
const INCIDENCIAS = "it/soporte-incidencias";

/** One page of the list, newest first: 12 conversations, spike figures. */
export const CONVERSATION_ROWS: ConversationRow[] = [
  row(
    12,
    "544b3436-aa95-476e-b9bb-30ec1be23ea8",
    SUPPORT,
    "luis",
    "2026-11-18T18:26:00Z",
    2,
    2,
    [3, 0, 0, 2],
    [VACACIONES, VIAJES],
  ),
  row(
    11,
    "b58b2d8b-ce81-45bf-89fc-e9e3d390ffb4",
    SUPPORT,
    "luis",
    "2026-11-18T18:26:00Z",
    2,
    3,
    [0, 0, 0, 9],
    [VIAJES],
  ),
  row(
    10,
    "5c01875a-d45e-443b-80c9-ff9d7f0729e2",
    BILLING,
    "ana",
    "2026-11-18T18:25:00Z",
    2,
    2,
    [0, 2, 0, 3],
    [FORMACION],
  ),
  row(
    9,
    "6bf41fb3-53c6-47d0-963e-ccb4472f07ea",
    SUPPORT,
    "ana",
    "2026-11-18T18:24:00Z",
    2,
    2,
    [0, 0, 0, 0],
    [TELETRABAJO],
  ),
  row(
    8,
    "40b878c1-e094-4ea5-97d6-22fb711dc5a1",
    SUPPORT,
    "luis",
    "2026-11-18T18:24:00Z",
    3,
    3,
    [2, 0, 1, 4],
    [VACACIONES, INCIDENCIAS],
  ),
  row(
    7,
    "fb2f01c6-52f2-422d-9fe3-ec88c544abfa",
    SUPPORT,
    "ana",
    "2026-11-18T18:23:00Z",
    2,
    2,
    [0, 0, 0, 2],
    [FORMACION],
  ),
  row(
    6,
    "13d29cda-15fd-4022-b828-9fefc0cc91cd",
    SUPPORT,
    null,
    "2026-11-18T18:23:00Z",
    2,
    2,
    [0, 2, 0, 4],
    [INCIDENCIAS],
  ),
  row(
    5,
    "bca31e69-ced7-4c26-a6ca-24b39820d973",
    SUPPORT,
    "luis",
    "2026-11-18T18:22:00Z",
    2,
    2,
    [4, 0, 0, 8],
    [VACACIONES, TELETRABAJO],
  ),
  row(
    4,
    "e6162f04-c09c-492c-b0ad-c83800397a53",
    BILLING,
    "ana",
    "2026-11-18T18:22:00Z",
    2,
    2,
    [0, 0, 0, 7],
    [VIAJES],
  ),
  row(
    3,
    "0c784149-7d0e-4d1e-b2c4-bbc8065fa4b6",
    SUPPORT,
    "ana",
    "2026-11-18T18:21:00Z",
    2,
    2,
    [0, 0, 0, 4],
    [FORMACION],
  ),
  row(
    2,
    "34300482-d788-4ce9-9bdc-c8ad91bd082e",
    SUPPORT,
    "luis",
    "2026-11-18T18:21:00Z",
    3,
    2,
    [3, 2, 0, 5],
    [VACACIONES, VIAJES],
  ),
  row(
    1,
    "b0ef0ea3-132b-43ea-be74-a1361788f301",
    BILLING,
    "ana",
    "2026-11-18T18:20:00Z",
    2,
    2,
    [0, 0, 0, 4],
    [TELETRABAJO],
  ),
];

/** Conversations with at least one omission of each kind, over the given rows. */
export function issueCountsOf(rows: ConversationRow[]): IssueCounts {
  const having = (kind: OmissionKind): number =>
    rows.filter((r) => (r.omissionsByKind[kind] ?? 0) > 0).length;
  return {
    stale_context: having("stale_context"),
    no_retrieval: having("no_retrieval"),
    tool_failed: having("tool_failed"),
    context_ignored: having("context_ignored"),
  };
}

/** Sum of the omissions of one kind over the rows. */
function totalOf(kind: OmissionKind): number {
  return CONVERSATION_ROWS.reduce(
    (n, r) => n + (r.omissionsByKind[kind] ?? 0),
    0,
  );
}

const RANGE = { from: "2026-11-11T00:00:00Z", to: "2026-11-19T00:00:00Z" };

/** `GET /omissions/summary` of the sample: every kind available. */
export const UX_OMISSIONS: OmissionSummary = {
  environmentId: "env_prod_8c1f",
  range: RANGE,
  agentId: null,
  kinds: OMISSION_KINDS.map((kind) => ({
    kind,
    label: OMISSION_CATALOG[kind].label,
    definition: OMISSION_CATALOG[kind].definition,
    status: "available",
    count: totalOf(kind),
    reason: null,
    unlockedBy: null,
  })),
};

const C6_COVERAGE: C6Coverage = {
  total: 61,
  known: 61,
  ambiguous: 0,
  unknown: [],
  knownByLevel: { N1: 0, N2: 61 },
  sources: { known: 11, retrieved: 11 },
};

const FIGURES: Record<MetricId, [number, number]> = {
  M3: [21, 21],
  M4: [5, 5],
  M5: [24, 26],
  M8: [9, 61],
  M8_SCORED: [61, 61],
  M8_COMPLETE: [18, 18],
  C6: [12, 61],
};

function metric(id: MetricId): MetricResult {
  const spec = METRIC_CATALOG[id];
  const [numerator, denominator] = FIGURES[id];
  return {
    id,
    label: spec.label,
    unit: spec.unit,
    definition: spec.definition,
    status: "available",
    numerator,
    denominator,
    ratio: numerator / denominator,
    reason: null,
    unlockedBy: null,
    coverage: id === "C6" ? C6_COVERAGE : null,
  };
}

/** `GET /metrics` of the sample (spike figures). */
export const UX_METRICS: EnvironmentMetrics = {
  environmentId: "env_prod_8c1f",
  range: RANGE,
  agentId: null,
  metrics: METRIC_IDS.map(metric),
  unlinkedAssessments: { numerator: 0, denominator: 61 },
};

/** A metric of the sample by id (every id is present). */
export function uxMetric(id: MetricId): MetricResult {
  return UX_METRICS.metrics.find((m) => m.id === id) ?? metric(id);
}
