<script setup lang="ts">
/** The form of a rule, to create one or change it, with the preview of what it would do. */
import { useMutation } from "@tanstack/vue-query";
import { SelectGroup, SelectLabel } from "reka-ui";
import { computed, ref, watch } from "vue";
import ConditionChart from "@/components/alerts/ConditionChart.vue";
import FormDialog from "@/components/app/FormDialog.vue";
import PreviewVerdict from "@/components/alerts/PreviewVerdict.vue";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import SegmentedSwitch from "@/components/views/SegmentedSwitch.vue";
import { RULE_NOTICE, useAlertActions } from "@/composables/useAlertActions";
import { useConditionPreview } from "@/composables/useConditionPreview";
import {
  createAlertRuleMutation,
  updateAlertRuleMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type {
  AlertsChannelBody as Channel,
  AlertsMetricBody as Metric,
  AlertsRuleBody as Rule,
} from "@/generated/api/types.gen";
import {
  MAX_RULE_CHANNELS,
  conditionOf,
  defaultThreshold,
  emptyRuleForm,
  minSamplesError,
  ruleFormOf,
  thresholdError,
  thresholdUnit,
} from "@/lib/alert-form";
import {
  CHANNEL_TYPE_LABEL,
  COMPARATORS,
  FAMILY_LABEL,
  REPEATS,
  WINDOWS,
  isSampled,
  metricLabel,
  ruleSentence,
  sampleNoun,
} from "@/lib/alerts";
import {
  ApiError,
  errorCode,
  errorMessage,
  validationIssues,
} from "@/lib/errors";
import type { Notice } from "@/lib/notice";

const props = defineProps<{
  projectId: string;
  /** The rule to change; null to create one. */
  rule: Rule | null;
  environments: ReadonlyArray<{ id: string; name: string }>;
  /** Environment a new rule starts with. */
  environmentId: string;
  metrics: Metric[];
  channels: Channel[];
}>();
const emit = defineEmits<{
  saved: [notice: Notice];
  /** The organization has all the rules it may have. */
  limit: [error: unknown];
}>();
const open = defineModel<boolean>("open", { required: true });

const form = ref(emptyRuleForm(props.environmentId));
const submitted = ref(false);
const nameError = ref("");
/** The fields the server may refuse that show it under themselves, besides the name. */
const REFUSABLE = ["threshold", "minSamples", "channelIds"] as const;
type Refusable = (typeof REFUSABLE)[number];
const refusals = ref<Partial<Record<Refusable, string>>>({});
const error = ref("");
const initial = ref("");
const dirty = computed(() => JSON.stringify(form.value) !== initial.value);

// The dialog is mounted already open: its fields are set at once.
watch(open, reset, { immediate: true });
function reset(isOpen: boolean): void {
  if (!isOpen) return;
  form.value =
    props.rule === null
      ? emptyRuleForm(props.environmentId)
      : ruleFormOf(
          props.rule,
          props.metrics.find((m) => m.id === props.rule?.metric),
        );
  submitted.value = false;
  nameError.value = "";
  refusals.value = {};
  error.value = "";
  initial.value = JSON.stringify(form.value);
}

const metric = computed(() =>
  props.metrics.find((m) => m.id === form.value.metric),
);
const families = computed(() => {
  const out: { family: string; label: string; metrics: Metric[] }[] = [];
  for (const m of props.metrics) {
    const label = FAMILY_LABEL[m.family] ?? m.family;
    const group = out.find((g) => g.label === label);
    if (group) group.metrics.push(m);
    else out.push({ family: m.family, label, metrics: [m] });
  }
  return out;
});

function pickMetric(id: string): void {
  const next = props.metrics.find((m) => m.id === id);
  if (!next) return;
  form.value.metric = id;
  if (!next.stats.includes(form.value.stat))
    form.value.stat = next.stats[0] ?? "";
  form.value.threshold = defaultThreshold(id);
}
const metricModel = computed({
  get: () => form.value.metric,
  set: pickMetric,
});
const windowModel = computed({
  get: () => String(form.value.window),
  set: (v: string) => {
    const match = WINDOWS.find((w) => String(w.seconds) === v);
    if (match) form.value.window = match.seconds;
  },
});

const usesMin = computed(() => isSampled(form.value.stat));
const thresholdMessage = computed(() => {
  const m = metric.value;
  if (!m) return "";
  const typed =
    form.value.threshold.trim() === "" && !submitted.value
      ? ""
      : thresholdError(form.value, m);
  return typed || (refusals.value.threshold ?? "");
});
const minMessage = computed(
  () => minSamplesError(form.value) || (refusals.value.minSamples ?? ""),
);
// What the server refused no longer holds once the field changes.
watch(
  () => [form.value.threshold, form.value.metric, form.value.stat],
  () => delete refusals.value.threshold,
);
watch(
  () => form.value.minSamples,
  () => delete refusals.value.minSamples,
);
watch(
  () => form.value.channelIds,
  () => delete refusals.value.channelIds,
);

const condition = computed(() => conditionOf(form.value, metric.value));
const preview = useConditionPreview(props.projectId, () =>
  open.value ? condition.value : null,
);
const environmentName = computed(
  () =>
    props.environments.find((e) => e.id === form.value.environmentId)?.name ??
    "this environment",
);
const sentence = computed(() => {
  const c = condition.value;
  const m = metric.value;
  if (!c || !m) return "";
  return ruleSentence(
    { ...c, metric: m, minSamples: c.minSamples ?? 0 },
    {
      environment: environmentName.value,
      severity: form.value.severity,
      channels: props.channels
        .filter((ch) => form.value.channelIds.includes(ch.id))
        .map((ch) => CHANNEL_TYPE_LABEL[ch.type]),
    },
  );
});

function toggleChannel(id: string, on: boolean): void {
  form.value.channelIds = on
    ? [...form.value.channelIds, id]
    : form.value.channelIds.filter((c) => c !== id);
}

const channelsFull = computed(
  () => form.value.channelIds.length >= MAX_RULE_CHANNELS,
);

const create = useMutation(createAlertRuleMutation());
const update = useMutation(updateAlertRuleMutation());
const { refresh } = useAlertActions(props.projectId);
const saving = computed(() => create.isPending.value || update.isPending.value);

async function send(): Promise<Notice | null> {
  const c = condition.value;
  if (!c) return null;
  const shared = {
    name: form.value.name.trim(),
    metric: c.metric,
    stat: c.stat,
    comparator: c.comparator,
    threshold: c.threshold,
    windowSeconds: c.windowSeconds,
    ...(c.minSamples === undefined ? {} : { minSamples: c.minSamples }),
    severity: form.value.severity,
    repeatEvery: form.value.repeatEvery,
    channelIds: form.value.channelIds,
  };
  const target = props.rule;
  if (target === null) {
    const added = await create.mutateAsync({
      path: { projectId: props.projectId },
      body: { ...shared, environmentId: c.environmentId },
    });
    return { testid: RULE_NOTICE, title: `“${added.name}” is created` };
  }
  const saved = await update.mutateAsync({
    path: { projectId: props.projectId, ruleId: target.id },
    body: shared,
  });
  return { testid: RULE_NOTICE, title: `“${saved.name}” is saved` };
}

function fail(e: unknown): void {
  if (errorCode(e) === "limit_reached") {
    open.value = false;
    emit("limit", e);
    return;
  }
  if (e instanceof ApiError && e.code === "CONFLICT") {
    nameError.value = `A rule named “${form.value.name.trim()}” already exists in ${environmentName.value}. Pick another name.`;
    return;
  }
  if (!showOnFields(e))
    error.value = errorMessage(e, "Could not save the rule.");
}

/** Puts each issue of a VALIDATION error on its field; false when one has no field here. */
function showOnFields(e: unknown): boolean {
  const issues = validationIssues(e);
  let all = issues.length > 0;
  for (const { path, message } of issues) {
    const text = message.charAt(0).toUpperCase() + message.slice(1);
    const field = REFUSABLE.find((f) => f === path[0]);
    if (path[0] === "name") nameError.value = text;
    else if (field === "minSamples" && !usesMin.value) all = false;
    else if (field) refusals.value[field] = text;
    else all = false;
  }
  return all;
}

async function submit(): Promise<void> {
  submitted.value = true;
  nameError.value = form.value.name.trim() === "" ? "Enter a name." : "";
  refusals.value = {};
  error.value = "";
  if (saving.value || nameError.value !== "") return;
  try {
    const notice = await send();
    if (notice === null) return;
    await refresh();
    open.value = false;
    emit("saved", notice);
  } catch (e) {
    fail(e);
  }
}
</script>

<template>
  <FormDialog
    v-model:open="open"
    :title="rule === null ? 'New rule' : 'Edit rule'"
    description="Watches one metric of an environment and notifies the channels you pick."
    :submit-label="rule === null ? 'Create rule' : 'Save rule'"
    :blocked="saving || !condition"
    :busy="saving"
    :dirty="dirty"
    :error="error"
    testid="alert-rule"
    @submit="submit"
  >
    <div class="grid gap-3 sm:grid-cols-2">
      <div class="flex flex-col gap-1.75">
        <Label for="alert-rule-name">Name</Label>
        <Input
          id="alert-rule-name"
          v-model="form.name"
          maxlength="120"
          autocomplete="off"
          :aria-invalid="nameError !== ''"
          :aria-describedby="nameError ? 'alert-rule-name-error' : undefined"
          data-testid="alert-rule-name-input"
          @update:model-value="nameError = ''"
        />
        <p
          v-if="nameError"
          id="alert-rule-name-error"
          class="text-[13px] text-destructive"
          data-testid="alert-rule-name-error"
        >
          {{ nameError }}
        </p>
      </div>
      <div class="flex flex-col gap-1.75">
        <Label for="alert-rule-environment">Environment</Label>
        <Select v-model="form.environmentId" :disabled="rule !== null">
          <SelectTrigger
            id="alert-rule-environment"
            class="w-full"
            data-testid="alert-rule-environment"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem v-for="e in environments" :key="e.id" :value="e.id">{{
              e.name
            }}</SelectItem>
          </SelectContent>
        </Select>
      </div>
    </div>

    <div class="grid gap-3 sm:grid-cols-2">
      <div class="flex flex-col gap-1.75">
        <Label for="alert-rule-metric">Metric</Label>
        <Select v-model="metricModel">
          <SelectTrigger
            id="alert-rule-metric"
            class="w-full"
            aria-describedby="alert-rule-metric-unit"
            data-testid="alert-rule-metric"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup v-for="g in families" :key="g.label">
              <SelectLabel
                class="px-2 py-1.5 text-xs font-medium text-muted-foreground"
                >{{ g.label }}</SelectLabel
              >
              <SelectItem
                v-for="m in g.metrics"
                :key="m.id"
                :value="m.id"
                :data-testid="`alert-rule-metric-${m.id}`"
                >{{ metricLabel(m) }}</SelectItem
              >
            </SelectGroup>
          </SelectContent>
        </Select>
        <p
          v-if="metric"
          id="alert-rule-metric-unit"
          class="text-xs text-muted-foreground"
        >
          Unit:
          {{
            form.stat === "ratio"
              ? "percent"
              : metric.unit === "ms"
                ? "seconds"
                : metric.unit
          }}
        </p>
      </div>
      <div class="flex flex-col items-start gap-1.75">
        <span class="text-sm font-medium">Stat</span>
        <div data-testid="alert-rule-stat" :data-value="form.stat">
          <SegmentedSwitch
            v-model="form.stat"
            :options="(metric?.stats ?? []).map((s) => ({ id: s, label: s }))"
            label="Stat"
            testid="alert-rule-stat"
          />
        </div>
      </div>
    </div>

    <div class="flex flex-wrap gap-x-6 gap-y-4">
      <div class="flex flex-col gap-1.75">
        <span class="text-sm font-medium">Notify when the value is</span>
        <div class="flex items-center gap-2">
          <Select v-model="form.comparator">
            <SelectTrigger
              class="w-28"
              aria-label="Comparator"
              data-testid="alert-rule-comparator"
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem v-for="c in COMPARATORS" :key="c.id" :value="c.id">{{
                c.label
              }}</SelectItem>
            </SelectContent>
          </Select>
          <Input
            v-model="form.threshold"
            class="w-28 font-mono"
            inputmode="decimal"
            aria-label="Threshold"
            :aria-invalid="thresholdMessage !== ''"
            :aria-describedby="
              thresholdMessage ? 'alert-rule-threshold-error' : undefined
            "
            data-testid="alert-rule-threshold"
          />
          <span class="text-sm text-muted-foreground">{{
            metric ? thresholdUnit(form, metric) : ""
          }}</span>
        </div>
        <p
          v-if="thresholdMessage"
          id="alert-rule-threshold-error"
          class="text-[13px] text-destructive"
          data-testid="alert-rule-threshold-error"
        >
          {{ thresholdMessage }}
        </p>
      </div>
      <div class="flex flex-col items-start gap-1.75">
        <span class="text-sm font-medium">Over the last</span>
        <div data-testid="alert-rule-window" :data-value="form.window">
          <SegmentedSwitch
            v-model="windowModel"
            :options="
              WINDOWS.map((w) => ({
                id: String(w.seconds),
                label: w.short,
              }))
            "
            label="Window"
            testid="alert-rule-window"
          />
        </div>
      </div>
    </div>

    <div v-if="usesMin" class="flex flex-col gap-1.75">
      <Label for="alert-rule-min-samples">At least</Label>
      <div class="flex flex-wrap items-center gap-2">
        <Input
          id="alert-rule-min-samples"
          v-model="form.minSamples"
          class="w-24 font-mono"
          inputmode="numeric"
          :aria-invalid="minMessage !== ''"
          :aria-describedby="
            minMessage ? 'alert-rule-min-samples-error' : undefined
          "
          data-testid="alert-rule-min-samples"
        />
        <span class="text-sm text-muted-foreground"
          >{{ metric ? sampleNoun(metric) : "" }} in the window, or the rule
          reads no data</span
        >
      </div>
      <p
        v-if="minMessage"
        id="alert-rule-min-samples-error"
        class="text-[13px] text-destructive"
        data-testid="alert-rule-min-samples-error"
      >
        {{ minMessage }}
      </p>
    </div>

    <div class="grid gap-3 sm:grid-cols-2">
      <div class="flex flex-col items-start gap-1.75">
        <span class="text-sm font-medium">Severity</span>
        <div data-testid="alert-rule-severity" :data-value="form.severity">
          <SegmentedSwitch
            v-model="form.severity"
            :options="[
              { id: 'warning', label: 'Warning' },
              { id: 'critical', label: 'Critical' },
            ]"
            label="Severity"
            testid="alert-rule-severity"
          />
        </div>
      </div>
      <div class="flex flex-col gap-1.75">
        <Label for="alert-rule-repeat">Repeat the notice while it fires</Label>
        <Select v-model="form.repeatEvery">
          <SelectTrigger
            id="alert-rule-repeat"
            class="w-full"
            data-testid="alert-rule-repeat"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem v-for="r in REPEATS" :key="r.id" :value="r.id">{{
              r.label
            }}</SelectItem>
          </SelectContent>
        </Select>
      </div>
    </div>

    <fieldset
      class="flex flex-col gap-2"
      :aria-describedby="
        refusals.channelIds ? 'alert-rule-channels-error' : undefined
      "
    >
      <legend class="mb-2 text-sm font-medium">Channels</legend>
      <p v-if="channels.length === 0" class="text-[13px] text-muted-foreground">
        This project has no channel yet. The rule still fires and shows in the
        notifications.
      </p>
      <div v-for="c in channels" :key="c.id" class="flex items-center gap-2">
        <Checkbox
          :id="`alert-rule-channel-${c.id}`"
          :model-value="form.channelIds.includes(c.id)"
          :disabled="channelsFull && !form.channelIds.includes(c.id)"
          :data-testid="`alert-rule-channel-${c.id}`"
          @update:model-value="toggleChannel(c.id, $event === true)"
        />
        <Label :for="`alert-rule-channel-${c.id}`" class="font-normal">
          {{ CHANNEL_TYPE_LABEL[c.type] }}
          <span class="text-xs text-muted-foreground">{{ c.name }}</span>
        </Label>
      </div>
      <p
        v-if="channels.length > MAX_RULE_CHANNELS"
        class="text-xs text-muted-foreground"
      >
        A rule sends to {{ MAX_RULE_CHANNELS }} channels at most.
      </p>
      <p
        v-if="refusals.channelIds"
        id="alert-rule-channels-error"
        class="text-[13px] text-destructive"
        data-testid="alert-rule-channels-error"
      >
        {{ refusals.channelIds }}
      </p>
    </fieldset>

    <section
      class="flex flex-col gap-2.5 rounded-xl border border-border bg-sidebar px-3.5 py-3"
      aria-label="Preview"
      data-testid="alert-rule-preview"
    >
      <PreviewVerdict
        v-if="metric"
        :preview="preview"
        :metric="metric"
        :stat="form.stat"
        :min-samples="Number(form.minSamples)"
        :window-seconds="form.window"
        :environment="environmentName"
      />
      <ConditionChart
        v-if="metric && condition && !preview.failed.value"
        :preview="preview"
        :metric="metric"
        :stat="form.stat"
        :comparator="form.comparator"
        :threshold="condition.threshold"
        :min-samples="Number(form.minSamples)"
        testid="alert-rule-preview"
        chart-testid="alert-rule-preview-chart"
      />
      <p v-if="sentence" class="text-sm leading-relaxed">{{ sentence }}</p>
    </section>
  </FormDialog>
</template>
