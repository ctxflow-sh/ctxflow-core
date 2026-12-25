/**
 * The data side of Health as display groups: each figure of `HealthSummary.data` becomes a tile
 * (label, value, sub-line, drill-down) or a list line. A figure without a value carries the reason
 * of the server in `why`, never a 0.
 */
import type { RouteLocationRaw } from "vue-router";
import type { Figure } from "@/lib/figure";
import { displayName } from "#shared/display-name";
import { formatDateTime, formatRatio, formatSeconds, plural } from "./format";
import { NOT_THROUGH_HINT } from "./pipeline-list";
import { ledgerTo } from "./trace-links";
import type { StateTone } from "./state-tone";
import type {
  AnalyticsPipelineLastRun as PipelineLastRun,
  AnalyticsHealthDataBody as HealthData,
} from "@/generated/api/types.gen";

/** Why a tile has no value: the (i) next to its label. */
interface KpiWhy {
  text: string;
  unlockedBy: string | null;
  docsPath: string | null;
}

/** The test ids of a row, its label and its value. */
interface TestIds {
  row: string;
  label: string;
  value: string;
}

/** One figure of a group. */
interface Kpi {
  id: string;
  label: string;
  value: string;
  sub?: string;
  /** The sub-line is too long to share the row: it has a line of its own, kept when there is none. */
  subBelow?: boolean;
  to: RouteLocationRaw;
  spark: number[] | null;
  tone: StateTone;
  why: KpiWhy | null;
  /** Always-on explanation of the figure: the (i) next to its label when the tile has no `why`. */
  hint?: string;
  /** The test ids of the row, its label and its value, when they are not the `kpi-*` ones. */
  testids?: TestIds;
}

/** One line of a group's list (the last run of a pipeline, the last rejection of a key). */
interface KpiLine {
  id: string;
  tone: StateTone;
  subject: string;
  what: string;
  when: string | null;
  to: RouteLocationRaw | null;
}

/** A group of figures with its title and an optional list below. */
export interface KpiGroup {
  id: "ingest" | "pipelines" | "artifacts" | "freshness";
  title: string;
  kpis: Kpi[];
  linesTitle: string | null;
  lines: KpiLine[];
  /** Said when the list has no line. */
  emptyLines: string | null;
  /** Shown under the group, e.g. the artifacts per kind. */
  note: string | null;
  /** Where the full list is, when the group cuts it. */
  more: { text: string; to: RouteLocationRaw } | null;
}

/** Links of the views behind the figures. */
export interface KpiLinks {
  /** The range of the page, kept on every link. */
  range: { from: string; to: string };
  pathOf: (segment: string) => string;
  keysHref: string;
  /** Seq of the newest readable event (first of the newest ledger page); null when there is none. */
  lastEventSeq: number | null;
}

const NO_VALUE = "—";

/** The titles and labels of the groups of the data side, known before any figure. */
const GROUPS = {
  ingest: {
    title: "OTLP ingest",
    linesTitle: "Last rejection per key",
    labels: {
      spans: "Spans received",
      "last-agent": "Last agent data",
      "last-ingestion": "Last ingestion data",
      "data-received": "Data received",
    },
  },
  pipelines: {
    title: "Pipelines",
    linesTitle: "Last run per pipeline",
    labels: {
      runs: "Runs",
      "failed-runs": "Failed runs",
      "not-through": "Inputs that did not get through",
      duration: "Run duration",
    },
  },
  artifacts: {
    title: "Artifacts",
    linesTitle: null,
    labels: {
      artifacts: "New artifacts",
      versions: "New versions",
      "documents-updated": "Documents updated",
      chunks: "Index writes",
    },
  },
  freshness: {
    title: "Context freshness",
    linesTitle: null,
    labels: { "stale-turns": "Turns with stale context" },
  },
} as const;

/** The groups each tab of the page shows, in display order: a group is on one tab only. */
export const TAB_GROUPS = {
  overview: ["freshness"],
  pipelines: ["ingest", "artifacts", "pipelines"],
} as const satisfies Record<string, ReadonlyArray<KpiGroup["id"]>>;

/** The signal families the environment sends, out of the ones collected, and how many stopped. */
interface ReceivedSignals {
  active: number;
  collected: number;
  stopped: number;
}

/** The row that leads to what the environment sends: its link and test ids are known before its value. */
const RECEIVED_ROW = {
  segment: "data-received",
  testids: {
    row: "secondary-data-received",
    label: "secondary-label",
    value: "secondary-value",
  },
} as const;

/**
 * The room a group keeps under its figures for a usual answer: rows of its list, the link under them and its
 * note. A longer answer makes the group taller.
 */
interface GroupRoom {
  lines: number;
  link: boolean;
  note: boolean;
}

const ROOM: Record<KpiGroup["id"], GroupRoom> = {
  // Two rows also cover the taller "no rejection" sentence.
  ingest: { lines: 2, link: true, note: false },
  // The server lists the last run of five pipelines at most, then links to the rest.
  pipelines: { lines: 5, link: true, note: false },
  artifacts: { lines: 0, link: false, note: true },
  freshness: { lines: 0, link: false, note: false },
};

/** A row of a group before its figure; `segment` is the view it already links to. */
export interface PendingRow {
  label: string;
  segment?: string;
  testids?: TestIds;
}

function pendingRow(id: string, label: string): PendingRow {
  return id === "data-received" ? { label, ...RECEIVED_ROW } : { label };
}

/** The groups as they show before any figure. */
export const PENDING_GROUPS: ReadonlyArray<{
  id: KpiGroup["id"];
  title: string;
  rows: readonly PendingRow[];
  linesTitle: string | null;
  /** Its rows have their sub-line on a line of its own. */
  subBelow?: boolean;
  room: GroupRoom;
}> = (["ingest", "pipelines", "artifacts", "freshness"] as const).map((id) => ({
  id,
  title: GROUPS[id].title,
  rows: Object.entries(GROUPS[id].labels).map(([row, label]) =>
    pendingRow(row, label),
  ),
  linesTitle: GROUPS[id].linesTitle,
  subBelow: id === "freshness",
  room: ROOM[id],
}));

/** `240 ms` under a second, else `6 min`, `2 h 14 min`. */
function formatMillis(ms: number): string {
  return ms < 1000 ? `${Math.round(ms)} ms` : formatSeconds(ms / 1000);
}

function whyOf(f: Figure<unknown>): KpiWhy | null {
  return f.status === "unavailable"
    ? { text: f.reason, unlockedBy: f.unlockedBy, docsPath: f.docsPath }
    : null;
}

/** A tile of a figure: the value of `show` when there is one, else "—" and the why. */
function tile<T>(
  f: Figure<T>,
  base: Pick<Kpi, "id" | "label" | "to" | "hint" | "subBelow">,
  show: (
    v: T,
  ) => Pick<Kpi, "value"> & Partial<Pick<Kpi, "sub" | "spark" | "tone">>,
): Kpi {
  const shown = f.value === null ? null : show(f.value);
  return {
    ...base,
    value: shown?.value ?? NO_VALUE,
    sub: shown?.sub,
    spark: shown?.spark ?? null,
    tone: shown?.tone ?? "neutral",
    why: whyOf(f),
  };
}

/** Why a key was rejected, in words. */
const REJECTION_TEXT = {
  revoked: "revoked key still in use",
  wrong_secret: "wrong secret",
} as const;

/** Side of the ingest as a tile: the newest event, or "—" and why none. */
function sideTile(
  id: string,
  label: string,
  at: string | null,
  none: string,
  to: RouteLocationRaw,
): Kpi {
  return {
    id,
    label,
    value: at === null ? NO_VALUE : formatDateTime(at),
    to,
    spark: null,
    tone: "neutral",
    why: at === null ? { text: none, unlockedBy: null, docsPath: null } : null,
  };
}

/** The tone of a last run: an open run is no verdict yet. */
const RUN_TONE: Record<PipelineLastRun["status"], StateTone> = {
  failed: "failed",
  open: "neutral",
  ok: "ok",
};

/** The row of the data side that leads to what the environment sends. Its view is not tied to a range. */
function receivedTile(received: ReceivedSignals, links: KpiLinks): Kpi {
  return {
    id: "data-received",
    label: GROUPS.ingest.labels["data-received"],
    value: `${received.active}/${received.collected}`,
    to: links.pathOf(RECEIVED_ROW.segment),
    spark: null,
    tone: received.stopped > 0 ? "attention" : "neutral",
    why: null,
    testids: RECEIVED_ROW.testids,
  };
}

/** The four groups of the data side. */
export function dataGroups(
  data: HealthData,
  links: KpiLinks,
  received: ReceivedSignals,
  /** A shorter "why" of the freshness figure than the one of the figure itself. */
  freshnessWhy: KpiWhy | null = null,
): KpiGroup[] {
  const { range, pathOf } = links;
  const to = (segment: string, query: Record<string, string> = {}) => ({
    path: pathOf(segment),
    query: { ...range, ...query },
  });
  const { ingest, pipelines, artifacts, freshness } = data;

  const rejections: KpiLine[] = (ingest.rejections.value ?? []).map((r) => ({
    id: r.keyId,
    tone: "failed",
    subject: r.keyName,
    what: REJECTION_TEXT[r.reason],
    when: formatDateTime(r.at),
    to: links.keysHref,
  }));
  const lastRuns = pipelines.lastRuns.value;
  const kinds = artifacts.created.value?.byKind ?? [];

  return [
    {
      id: "ingest",
      title: GROUPS.ingest.title,
      kpis: [
        tile(
          ingest.received,
          {
            id: "spans",
            label: GROUPS.ingest.labels.spans,
            to: to("data-received"),
          },
          (v) => ({
            value: String(v.spans),
            sub: plural(v.traces, "trace"),
            spark: v.byDay.map((d) => d.spans),
          }),
        ),
        sideTile(
          "last-agent",
          GROUPS.ingest.labels["last-agent"],
          ingest.lastReceived.agent,
          "The agent has not sent a trace yet",
          to("data-received"),
        ),
        sideTile(
          "last-ingestion",
          GROUPS.ingest.labels["last-ingestion"],
          ingest.lastReceived.ingestion,
          "The ingestion has not sent any data yet",
          to("data-received"),
        ),
        receivedTile(received, links),
      ],
      linesTitle: GROUPS.ingest.linesTitle,
      lines: rejections,
      emptyLines:
        ingest.rejections.status === "unavailable"
          ? ingest.rejections.reason
          : "No key has a rejection on record.",
      note: null,
      more:
        links.lastEventSeq === null
          ? null
          : {
              text: `Last event in the ledger (#${links.lastEventSeq})`,
              to: ledgerTo(pathOf, { seq: links.lastEventSeq }),
            },
    },
    {
      id: "pipelines",
      title: GROUPS.pipelines.title,
      kpis: [
        tile(
          pipelines.runs,
          {
            id: "runs",
            label: GROUPS.pipelines.labels.runs,
            to: to("pipelines"),
          },
          (v) => ({
            value: String(v.total),
            spark: v.byDay.map((d) => d.runs),
          }),
        ),
        tile(
          pipelines.failedRuns,
          {
            id: "failed-runs",
            label: GROUPS.pipelines.labels["failed-runs"],
            to: to("pipelines", { status: "failed" }),
          },
          (v) => ({
            value: formatRatio(v.ratio) ?? NO_VALUE,
            sub: `${v.numerator} of ${plural(v.denominator, "run")}`,
            tone: v.numerator === 0 ? "ok" : "failed",
          }),
        ),
        tile(
          pipelines.notThrough,
          {
            id: "not-through",
            label: GROUPS.pipelines.labels["not-through"],
            hint: NOT_THROUGH_HINT,
            to: to("pipelines", { groupBy: "status", open: "notThrough" }),
          },
          (v) => ({ value: String(v), tone: v === 0 ? "ok" : "attention" }),
        ),
        tile(
          pipelines.duration,
          {
            id: "duration",
            label: GROUPS.pipelines.labels.duration,
            to: to("pipelines"),
          },
          (v) => ({
            value: formatMillis(v.p50Ms),
            sub: `p95 ${formatMillis(v.p95Ms)} · ${plural(v.runs, "run")}`,
          }),
        ),
      ],
      linesTitle: GROUPS.pipelines.linesTitle,
      lines: (lastRuns?.runs ?? []).map((r) => ({
        id: r.runRef,
        tone: RUN_TONE[r.status],
        subject: displayName({
          kind: "pipeline",
          sdkName: r.name,
          stepNames: r.stepNames,
          stepNameCount: r.stepNameCount,
          startedAt: r.startedAt,
        }).label,
        what: r.status,
        when: formatDateTime(r.startedAt),
        to: pathOf(`pipelines/${encodeURIComponent(r.runRef)}`),
      })),
      emptyLines:
        pipelines.lastRuns.status === "unavailable"
          ? pipelines.lastRuns.reason
          : null,
      note: null,
      more:
        lastRuns !== null && lastRuns.more > 0
          ? {
              text: `${lastRuns.more} more pipelines`,
              to: to("pipelines", { groupBy: "name" }),
            }
          : null,
    },
    {
      id: "artifacts",
      title: GROUPS.artifacts.title,
      kpis: [
        tile(
          artifacts.created,
          {
            id: "artifacts",
            label: GROUPS.artifacts.labels.artifacts,
            to: to("documents"),
          },
          (v) => ({
            value: String(v.byKind.reduce((n, k) => n + k.artifacts, 0)),
            spark: v.byDay.map((d) => d.artifacts),
          }),
        ),
        tile(
          artifacts.created,
          {
            id: "versions",
            label: GROUPS.artifacts.labels.versions,
            to: to("documents"),
          },
          (v) => ({
            value: String(v.byKind.reduce((n, k) => n + k.versions, 0)),
            spark: v.byDay.map((d) => d.versions),
          }),
        ),
        tile(
          artifacts.documentsUpdated,
          {
            id: "documents-updated",
            label: GROUPS.artifacts.labels["documents-updated"],
            to: to("documents"),
          },
          (v) => ({ value: String(v) }),
        ),
        tile(
          artifacts.chunks,
          {
            id: "chunks",
            label: GROUPS.artifacts.labels.chunks,
            to: to("index-health"),
          },
          (v) => ({
            value: String(v.written),
            sub: `${v.deleted} deleted`,
          }),
        ),
      ],
      linesTitle: null,
      lines: [],
      emptyLines: null,
      note:
        kinds.length === 0
          ? null
          : `By kind: ${kinds
              .map(
                (k) =>
                  `${k.kind === "" ? "plain value" : k.kind} ${k.artifacts} (${plural(k.versions, "version")})`,
              )
              .join(", ")}`,
      more: null,
    },
    {
      id: "freshness",
      title: GROUPS.freshness.title,
      kpis: [
        {
          ...tile(
            freshness,
            {
              id: "stale-turns",
              label: GROUPS.freshness.labels["stale-turns"],
              subBelow: true,
              to: to("conversations", { issue: "stale" }),
            },
            (v) => ({
              value: formatRatio(v.turns.ratio) ?? NO_VALUE,
              sub: `${v.turns.numerator} of ${plural(v.turns.denominator, "turn")} with a known source state`,
              spark: v.byDay.map((d) => d.stale),
              tone: v.turns.numerator === 0 ? "ok" : "attention",
            }),
          ),
          why: freshnessWhy ?? whyOf(freshness),
        },
      ],
      linesTitle: null,
      lines: [],
      emptyLines: null,
      note: null,
      more: null,
    },
  ];
}
