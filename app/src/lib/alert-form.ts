/** The form of a rule: what is typed, and what it says as a condition of the API. */
import {
  inputUnit,
  isSampled,
  unitFactor,
  windowOf,
  type Comparator,
  type Repeat,
  type Severity,
  type WindowSeconds,
} from "@/lib/alerts";
import type {
  AlertsMetricBody as Metric,
  AlertsRuleBody as Rule,
} from "@/generated/api/types.gen";

export interface RuleForm {
  name: string;
  environmentId: string;
  metric: string;
  stat: string;
  comparator: Comparator;
  /** In the unit shown: seconds, percent, minutes or the count. */
  threshold: string;
  window: WindowSeconds;
  minSamples: string;
  severity: Severity;
  repeatEvery: Repeat;
  channelIds: string[];
}

/** The most channels a rule may send to. */
export const MAX_RULE_CHANNELS = 5;

const DEFAULT_METRIC = "turns.latency";

/** A threshold to start from, in the unit shown, per metric. */
const DEFAULT_THRESHOLD: Readonly<Record<string, string>> = {
  "turns.count": "1000",
  "turns.latency": "4",
  "model_calls.count": "2000",
  "model_calls.latency": "8",
  "model_calls.tokens": "2000000",
  "tools.calls": "500",
  "tools.failures": "10",
  "tools.latency": "1",
  "ingest.lag": "2",
  "ingest.silence": "30",
  "pipelines.failed_runs": "2",
  "keys.rejected": "5",
};

/** The threshold a new condition on a metric starts with. */
export function defaultThreshold(metricId: string): string {
  return DEFAULT_THRESHOLD[metricId] ?? "5";
}

/** The form of a new rule. */
export function emptyRuleForm(environmentId: string): RuleForm {
  return {
    name: "",
    environmentId,
    metric: DEFAULT_METRIC,
    stat: "p95",
    comparator: ">",
    threshold: defaultThreshold(DEFAULT_METRIC),
    window: 900,
    minSamples: "10",
    severity: "warning",
    repeatEvery: "off",
    channelIds: [],
  };
}

/** The form of an existing rule. */
export function ruleFormOf(rule: Rule, metric: Metric | undefined): RuleForm {
  const factor = unitFactor({ unit: metric?.unit ?? "", stat: rule.stat });
  return {
    name: rule.name,
    environmentId: rule.environmentId,
    metric: rule.metric,
    stat: rule.stat,
    comparator: rule.comparator,
    threshold: String(Number((rule.threshold / factor).toFixed(6))),
    window: windowOf(rule.windowSeconds).seconds,
    minSamples: String(rule.minSamples),
    severity: rule.severity,
    repeatEvery: rule.repeatEvery,
    channelIds: [...rule.channelIds],
  };
}

/** The typed threshold in the unit of the metric, or null when it is not a number. */
function thresholdOf(form: RuleForm, metric: Metric): number | null {
  const text = form.threshold.trim();
  if (!/^-?(\d+(\.\d*)?|\.\d+)$/.test(text)) return null;
  return (
    Number(text) * unitFactor({ unit: metric.unit, stat: form.stat || "" })
  );
}

/** What the threshold is typed in, for its label. */
export function thresholdUnit(form: RuleForm, metric: Metric): string {
  return inputUnit({ unit: metric.unit, stat: form.stat });
}

/** What is wrong with the typed threshold; empty when nothing is. */
export function thresholdError(form: RuleForm, metric: Metric): string {
  if (thresholdOf(form, metric) !== null) return "";
  return form.stat === "ratio"
    ? "Enter a number, such as 5 or 12.5."
    : "Enter a number, such as 4 or 4.5.";
}

/** What is wrong with the typed minimum; empty when nothing is or the stat takes none. */
export function minSamplesError(form: RuleForm): string {
  if (!isSampled(form.stat)) return "";
  const n = Number(form.minSamples);
  return /^\d+$/.test(form.minSamples.trim()) && n >= 1 && n <= 1_000_000
    ? ""
    : "Enter a whole number from 1 to 1,000,000.";
}

/** The condition the form describes; null while it cannot be read. */
export function conditionOf(form: RuleForm, metric: Metric | undefined) {
  if (metric === undefined || form.environmentId === "") return null;
  const threshold = thresholdOf(form, metric);
  if (threshold === null || minSamplesError(form) !== "") return null;
  return {
    environmentId: form.environmentId,
    metric: form.metric,
    stat: form.stat,
    comparator: form.comparator,
    threshold,
    windowSeconds: form.window,
    ...(isSampled(form.stat) ? { minSamples: Number(form.minSamples) } : {}),
  };
}
