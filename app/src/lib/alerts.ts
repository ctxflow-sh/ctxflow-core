/** The words, units and formats of the alerts pages: one place for how a rule, a value and a time read. */
import { formatSeconds, formatCount, plural } from "@/lib/format";
import { projectPath } from "@/lib/nav";
import type {
  AlertsChannelBody as Channel,
  AlertsEpisodeBody as Episode,
  AlertsMetricBody as Metric,
  AlertsNewRuleBody as NewRule,
  AlertsPreviewRequestBody as PreviewRequest,
  AlertsRuleBody as Rule,
} from "@/generated/api/types.gen";

export type Comparator = Rule["comparator"];
export type Severity = Rule["severity"];
export type Repeat = Rule["repeatEvery"];
export type WindowSeconds = NewRule["windowSeconds"];
export type ChannelType = Channel["type"];
export type SeriesRange = NonNullable<PreviewRequest["range"]>;
export type Period = NonNullable<PreviewRequest["period"]>;

/** A tab of the alerts page; the first one is the address of the page itself. */
export type AlertsTab = "rules" | "history" | "channels";

export const ALERTS_TABS: ReadonlyArray<{ id: AlertsTab; label: string }> = [
  { id: "rules", label: "Rules" },
  { id: "history", label: "History" },
  { id: "channels", label: "Channels" },
];

/** The value of the environment filter that shows every environment. */
export const ALL_ENVIRONMENTS = "all";

/** Address of a tab of the alerts page of a project. */
export function alertsPath(
  projectId: string,
  tab: AlertsTab = "rules",
): string {
  const base = projectPath(projectId, "alerts");
  return tab === "rules" ? base : `${base}/${tab}`;
}

export const SEVERITY_TONE: Readonly<Record<Severity, string>> = {
  warning: "text-warning",
  critical: "text-destructive",
};

export const CHANNEL_TYPE_LABEL: Readonly<Record<ChannelType, string>> = {
  email: "Email",
  slack: "Slack",
  webhook: "Webhook",
};

/** A message that was not sent because its alert was closed by then. */
export const SKIPPED_DELIVERY = "Skipped: alert closed";

/** A pending message that is being sent now, not one that waits. */
export function isSending(d: { status: string; reason: string }): boolean {
  return d.status === "pending" && d.reason === "sending";
}

export const WINDOWS: ReadonlyArray<{
  seconds: WindowSeconds;
  short: string;
  /** As in "over the last 15 minutes". */
  long: string;
}> = [
  { seconds: 300, short: "5 min", long: "5 minutes" },
  { seconds: 900, short: "15 min", long: "15 minutes" },
  { seconds: 3600, short: "1 h", long: "hour" },
  { seconds: 21600, short: "6 h", long: "6 hours" },
  { seconds: 86400, short: "24 h", long: "24 hours" },
];

/** The window of a stored rule; the server accepts no other length. */
export function windowOf(seconds: number): (typeof WINDOWS)[number] {
  return (
    WINDOWS.find((w) => w.seconds === seconds) ?? {
      seconds: 900,
      short: formatSeconds(seconds),
      long: formatSeconds(seconds),
    }
  );
}

export const COMPARATORS: ReadonlyArray<{
  id: Comparator;
  label: string;
  /** For the silence rules, which compare a duration. */
  duration: string;
}> = [
  { id: ">", label: "above", duration: "more than" },
  { id: ">=", label: "at least", duration: "at least" },
  { id: "<", label: "below", duration: "less than" },
  { id: "<=", label: "at most", duration: "at most" },
];

export const REPEATS: ReadonlyArray<{ id: Repeat; label: string }> = [
  { id: "off", label: "Off" },
  { id: "1h", label: "Every hour" },
  { id: "4h", label: "Every 4 hours" },
  { id: "24h", label: "Every 24 hours" },
];

export const FAMILY_LABEL: Readonly<Record<string, string>> = {
  turns: "Turns",
  model_calls: "Model calls",
  tools: "Tools",
  omissions: "Omissions",
  ingest: "Ingest",
  silence: "Ingest",
  pipelines: "Pipelines",
  keys: "Keys",
};

/** The stats that need a minimum of samples. */
const SAMPLED = ["avg", "p95", "p99", "max", "ratio"];

/** Whether a stat says nothing over too few samples. */
export function isSampled(stat: string): boolean {
  return SAMPLED.includes(stat);
}

const SILENCE_METRIC = "ingest.silence";

/** What the samples of a metric are called: "at least 10 turns". */
export function sampleNoun(metric: Metric, count?: number): string {
  const noun = samplesOf(metric);
  return count === 1 ? noun.replace(/s$/, "") : noun;
}

function samplesOf(metric: Metric): string {
  if (metric.family === "omissions" || metric.family === "turns")
    return "turns";
  if (metric.family === "tools" || metric.family === "model_calls")
    return "calls";
  return metric.unit === "ms" ? "spans" : metric.unit;
}

/** The label of a metric without the note on its ratio: "Failed tool calls". */
export function metricLabel(metric: Metric): string {
  const note = metric.label.indexOf(" (");
  return note < 0 ? metric.label : metric.label.slice(0, note);
}

function lowerFirst(text: string): string {
  const [first = ""] = text;
  // An acronym stays as it is.
  return /^[A-Z]{2}/.test(text)
    ? text
    : first.toLowerCase() + text.slice(first.length);
}

/** What a stored value means: a ratio, milliseconds, minutes or a count with a unit. */
export interface ValueKind {
  unit: string;
  stat: string;
}

/**
 * A value of a metric as a person reads it: milliseconds in seconds with one decimal, a ratio as a percentage,
 * minutes, and a count with thousands separators and its unit. The server writes its notices the same way.
 */
export function formatValue(value: number, kind: ValueKind): string {
  if (kind.stat === "ratio")
    return `${(value * 100).toFixed(1).replace(/\.0$/, "")}%`;
  if (kind.unit === "ms") return `${(value / 1000).toFixed(1)} s`;
  const number = value.toLocaleString("en-US", { maximumFractionDigits: 2 });
  if (kind.unit === "minutes") return `${number} min`;
  if (kind.unit === "") return number;
  return `${number} ${number === "1" ? kind.unit.replace(/s$/, "") : kind.unit}`;
}

/** The unit a threshold is typed in. */
export function inputUnit(kind: ValueKind): string {
  if (kind.stat === "ratio") return "%";
  if (kind.unit === "ms") return "s";
  return kind.unit === "minutes" ? "min" : kind.unit;
}

/** How many stored units one typed unit is. */
export function unitFactor(kind: ValueKind): number {
  if (kind.stat === "ratio") return 0.01;
  return kind.unit === "ms" ? 1000 : 1;
}

/** Whether a value is on the wrong side of the threshold. */
export function breaches(
  value: number,
  comparator: Comparator,
  threshold: number,
): boolean {
  switch (comparator) {
    case ">":
      return value > threshold;
    case ">=":
      return value >= threshold;
    case "<":
      return value < threshold;
    case "<=":
      return value <= threshold;
  }
}

/** What a rule watches, as the list and the dialog have it. */
export interface RuleCondition {
  metric: Metric;
  stat: string;
  comparator: Comparator;
  threshold: number;
  windowSeconds: number;
  minSamples: number;
}

const STAT_WORDS: Readonly<Record<string, string>> = {
  avg: "Average",
  in: "Input",
  out: "Output",
  sum: "Sum of",
};

/** What the value is, without the threshold: "p95 turn latency", "Share of failed tool calls". */
export function measureName(metric: Metric, stat: string): string {
  const label = metricLabel(metric);
  if (stat === "ratio") return `Share of ${lowerFirst(label)}`;
  if (stat === "count" || stat === "minutes") return label;
  return `${STAT_WORDS[stat] ?? stat} ${lowerFirst(label)}`;
}

/** The value a condition compares with, formatted. */
function thresholdText(c: RuleCondition): string {
  return formatValue(c.threshold, { unit: c.metric.unit, stat: c.stat });
}

/** The one line of a rule in the list. */
export function conditionLine(c: RuleCondition): string {
  const comparator = COMPARATORS.find((o) => o.id === c.comparator);
  if (c.metric.id === SILENCE_METRIC)
    return `No span received for ${comparator?.duration ?? c.comparator} ${thresholdText(c)}`;
  const min = isSampled(c.stat)
    ? `, at least ${formatCount(c.minSamples)} ${sampleNoun(c.metric, c.minSamples)}`
    : "";
  return `${measureName(c.metric, c.stat)} ${comparator?.label ?? c.comparator} ${thresholdText(c)} over ${windowOf(c.windowSeconds).short}${min}`;
}

/** How often a rule of a window is checked, in milliseconds (as the server does). */
export function checkEveryMs(windowSeconds: number): number {
  if (windowSeconds <= 3600) return 60_000;
  return windowSeconds <= 21600 ? 300_000 : 1_800_000;
}

function cadenceText(windowSeconds: number): string {
  const ms = checkEveryMs(windowSeconds);
  return ms === 60_000 ? "every minute" : `every ${ms / 60_000} minutes`;
}

/** What a rule does, in full: the sentence of the dialog and of the rule sheet. */
export function ruleSentence(
  c: RuleCondition,
  where: {
    environment: string;
    severity: Severity;
    /** Names of the channels, or null to leave them out. */
    channels: readonly string[] | null;
  },
): string {
  const comparator = COMPARATORS.find((o) => o.id === c.comparator);
  const silence = c.metric.id === SILENCE_METRIC;
  const min = isSampled(c.stat)
    ? `, with at least ${formatCount(c.minSamples)} ${sampleNoun(c.metric, c.minSamples)}`
    : "";
  const what = silence
    ? `Notifies when nothing has been received in ${where.environment} for ${comparator?.duration ?? c.comparator} ${thresholdText(c)}.`
    : `Notifies when the ${lowerFirst(measureName(c.metric, c.stat))} in ${where.environment} is ${comparator?.label ?? c.comparator} ${thresholdText(c)} over the last ${windowOf(c.windowSeconds).long}${min}.`;
  const parts = [
    what,
    where.severity === "critical" ? "Critical." : "Warning.",
    `Checked ${cadenceText(c.windowSeconds)}.`,
  ];
  if (where.channels !== null)
    parts.push(
      where.channels.length === 0
        ? "Sends to no channel."
        : `Sends to ${new Intl.ListFormat("en-US").format(where.channels)}.`,
    );
  return parts.join(" ");
}

export const RANGES: ReadonlyArray<{
  id: SeriesRange;
  label: string;
  seconds: number;
}> = [
  { id: "6h", label: "6 h", seconds: 21_600 },
  { id: "24h", label: "24 h", seconds: 86_400 },
  { id: "7d", label: "7 d", seconds: 604_800 },
];

const PERIODS: ReadonlyArray<{ seconds: Period; label: string }> = [
  { seconds: 60, label: "1 min" },
  { seconds: 300, label: "5 min" },
  { seconds: 600, label: "10 min" },
  { seconds: 1800, label: "30 min" },
  { seconds: 3600, label: "1 h" },
  { seconds: 21600, label: "6 h" },
  { seconds: 86400, label: "1 day" },
];

/** The most points of a series. */
const MAX_POINTS = 500;

/** The periods a range can be drawn with: shorter than it, with at most 500 of them in it. */
export function periodsOf(range: SeriesRange): typeof PERIODS {
  const span = RANGES.find((r) => r.id === range)?.seconds ?? 0;
  return PERIODS.filter(
    (p) => p.seconds < span && span <= MAX_POINTS * p.seconds,
  );
}

/** The period to draw with: the chosen one when the range allows it, else the one nearest to the window. */
export function periodFor(
  range: SeriesRange,
  windowSeconds: number,
  chosen: Period | null,
): Period {
  const valid = periodsOf(range);
  const picked = valid.find((p) => p.seconds === chosen);
  if (picked) return picked.seconds;
  return valid.reduce<Period>(
    (best, p) =>
      Math.abs(p.seconds - windowSeconds) < Math.abs(best - windowSeconds)
        ? p.seconds
        : best,
    valid[0]?.seconds ?? 300,
  );
}

const CLOCK = new Intl.DateTimeFormat("en-GB", {
  hour: "2-digit",
  minute: "2-digit",
});
const DAY_CLOCK = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
  hour: "2-digit",
  minute: "2-digit",
});

/** `18:40`, or `3 Jan, 18:40` for another day than today. */
export function formatAlertClock(iso: string, now: number): string {
  const at = new Date(iso);
  const today = new Date(now).toDateString() === at.toDateString();
  return (today ? CLOCK : DAY_CLOCK).format(at);
}

/** `40 s ago`, `12 min ago`, `4 h ago`, `3 days ago`. */
export function formatAlertAgo(iso: string, now: number): string {
  const seconds = Math.max(0, Math.round((now - Date.parse(iso)) / 1000));
  if (seconds < 60) return `${seconds} s ago`;
  if (seconds < 3600) return `${Math.floor(seconds / 60)} min ago`;
  if (seconds < 86_400) return `${Math.floor(seconds / 3600)} h ago`;
  return `${plural(Math.floor(seconds / 86_400), "day")} ago`;
}

/** Why an episode closed without resolving. */
export const CLOSED_BY = {
  edited: "rule edited",
  disabled: "rule disabled",
  deleted: "rule deleted",
} as const;

/** How long an episode has lasted; an open one is counted until now. */
export function episodeLasted(episode: Episode, now: number): string {
  const end = episode.endedAt === null ? now : Date.parse(episode.endedAt);
  return formatSeconds((end - Date.parse(episode.startedAt)) / 1000);
}

/** The names of the channels a rule sends to, as their types: "Slack", "Email". */
export function channelTypesOf(
  ids: readonly string[],
  channels: readonly Channel[],
): { id: string; label: string; name: string }[] {
  return channels
    .filter((c) => ids.includes(c.id))
    .map((c) => ({
      id: c.id,
      label: CHANNEL_TYPE_LABEL[c.type],
      name: c.name,
    }));
}
