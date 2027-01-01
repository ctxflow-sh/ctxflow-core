<script setup lang="ts">
/**
 * One rule: what it does, how it is now, its value over time with its episodes, and its channels. It opens from the
 * name of a rule and from the address a notice links to.
 */
import { useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import { RouterLink, useRoute } from "vue-router";
import ConditionChart from "@/components/alerts/ConditionChart.vue";
import RuleActions from "@/components/alerts/RuleActions.vue";
import RuleState from "@/components/alerts/RuleState.vue";
import QueryState from "@/components/app/QueryState.vue";
import RowsSkeleton from "@/components/app/RowsSkeleton.vue";
import SuccessNotice from "@/components/app/SuccessNotice.vue";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import type { Silence } from "@/composables/useAlertActions";
import { useConditionPreview } from "@/composables/useConditionPreview";
import {
  getAlertRuleOptions,
  listAlertEpisodesOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import type {
  AlertsChannelBody as Channel,
  AlertsEpisodeBody as Episode,
  AlertsMetricBody as Metric,
  AlertsRuleBody as Rule,
} from "@/generated/api/types.gen";
import {
  alertsPath,
  channelTypesOf,
  formatAlertAgo,
  formatValue,
  isSampled,
  ruleSentence,
  windowOf,
} from "@/lib/alerts";
import { formatSeconds } from "@/lib/format";
import type { Notice } from "@/lib/notice";

const props = defineProps<{
  projectId: string;
  ruleId: string;
  metrics: Metric[];
  channels: Channel[];
  environmentName: (id: string) => string;
  now: number | null;
  canSilence: boolean;
  canConfigure: boolean;
  busy: boolean;
  /** What the last action on the rule did. */
  notice: Notice | null;
  /** Why the last action on the rule failed; empty when it did not. */
  error: string;
}>();
const emit = defineEmits<{
  silence: [rule: Rule, value: Silence];
  edit: [rule: Rule];
  toggle: [rule: Rule];
  delete: [rule: Rule];
  close: [];
}>();

const route = useRoute();
/** The channels tab, keeping the environment filter of the page. */
const channelsLink = computed(() => ({
  path: alertsPath(props.projectId, "channels"),
  query:
    route.query.environment === undefined
      ? {}
      : { environment: route.query.environment },
}));

const ruleQuery = useQuery(
  computed(() => ({
    ...getAlertRuleOptions({
      path: { projectId: props.projectId, ruleId: props.ruleId },
    }),
    refetchInterval: 30_000,
    retry: false,
  })),
);
const rule = computed(() => ruleQuery.data.value);
const metric = computed(() =>
  props.metrics.find((m) => m.id === rule.value?.metric),
);

const episodes = useQuery(
  computed(() => ({
    ...listAlertEpisodesOptions({
      path: { projectId: props.projectId },
      query: { ruleId: props.ruleId, limit: 100 },
    }),
    refetchInterval: 30_000,
  })),
);
const items = computed(() => episodes.data.value?.items ?? []);

const preview = useConditionPreview(props.projectId, () => {
  const r = rule.value;
  if (!r) return null;
  return {
    environmentId: r.environmentId,
    metric: r.metric,
    stat: r.stat,
    comparator: r.comparator,
    threshold: r.threshold,
    windowSeconds: windowOf(r.windowSeconds).seconds,
    ...(isSampled(r.stat) ? { minSamples: r.minSamples } : {}),
  };
});

const sentence = computed(() => {
  const r = rule.value;
  const m = metric.value;
  if (!r || !m) return "";
  return ruleSentence(
    { ...r, metric: m },
    {
      environment: props.environmentName(r.environmentId),
      severity: r.severity,
      channels: null,
    },
  );
});

function value(n: number): string {
  return formatValue(n, {
    unit: metric.value?.unit ?? "",
    stat: rule.value?.stat ?? "",
  });
}

const END_NOTE: Partial<Record<string, string>> = {
  edited: ", rule edited",
  disabled: ", rule disabled",
};

function episodeState(e: Episode): string {
  if (e.endReason === null) return "open";
  return e.endReason === "resolved" ? "resolved" : "closed";
}

function episodeText(e: Episode, now: number): string {
  const lasted = formatSeconds(
    ((e.endedAt === null ? now : Date.parse(e.endedAt)) -
      Date.parse(e.startedAt)) /
      1000,
  );
  const started = `Started ${formatAlertAgo(e.startedAt, now)}`;
  if (e.endReason === null) return `${started}, ${lasted} so far`;
  const why = END_NOTE[e.endReason] ?? "";
  return `${started}, lasted ${lasted}${why}`;
}

const open = computed({
  get: () => true,
  set: (value) => {
    if (!value) emit("close");
  },
});
</script>

<template>
  <Sheet v-model:open="open">
    <SheetContent
      side="right"
      class="w-full gap-0 overflow-y-auto sm:max-w-[35rem]"
      data-testid="alert-rule-sheet"
    >
      <SheetHeader class="pr-10">
        <SheetTitle>
          {{ rule?.name ?? "Rule" }}
          <span
            v-if="rule"
            :class="[
              'ml-1.5 font-mono text-[11px] font-normal',
              rule.severity === 'critical'
                ? 'text-destructive'
                : 'text-warning',
            ]"
            >{{ rule.severity }}</span
          >
        </SheetTitle>
        <SheetDescription>{{ sentence }}</SheetDescription>
        <RuleActions
          v-if="rule"
          class="mt-2 justify-start!"
          sheet
          :rule="rule"
          :can-silence="canSilence"
          :can-configure="canConfigure"
          :busy="busy"
          @silence="emit('silence', rule, $event)"
          @edit="emit('edit', rule)"
          @toggle="emit('toggle', rule)"
          @delete="emit('delete', rule)"
        />
      </SheetHeader>

      <SuccessNotice
        v-if="notice"
        class="mx-4 mb-2"
        variant="block"
        :title="notice.title"
        :detail="notice.detail"
        :testid="notice.testid"
      />

      <p
        v-if="error"
        role="alert"
        class="mx-4 mb-2 text-sm text-destructive"
        data-testid="alert-action-error"
      >
        {{ error }}
      </p>

      <QueryState
        :pending="ruleQuery.isPending.value"
        :error="ruleQuery.error.value"
        @retry="ruleQuery.refetch()"
      >
        <template #loading>
          <RowsSkeleton :rows="3" height="h-12" />
        </template>
        <template v-if="rule">
          <section
            class="grid grid-cols-3 gap-3 border-b border-border px-4 pb-4 text-sm"
            aria-label="Now"
          >
            <div class="flex flex-col gap-1">
              <span class="text-xs text-muted-foreground">State</span>
              <RuleState :rule="rule" :metric="metric" :now="now" />
            </div>
            <div class="flex flex-col gap-1">
              <span class="text-xs text-muted-foreground">Last value</span>
              <span class="font-mono">{{
                rule.lastValue === null ? "–" : value(rule.lastValue)
              }}</span>
            </div>
            <div class="flex flex-col gap-1">
              <span class="text-xs text-muted-foreground">Last checked</span>
              <time
                v-if="rule.lastEvaluatedAt && now !== null"
                class="font-mono"
                :datetime="rule.lastEvaluatedAt"
                :title="rule.lastEvaluatedAt"
                >{{ formatAlertAgo(rule.lastEvaluatedAt, now) }}</time
              >
              <span v-else class="font-mono">–</span>
            </div>
          </section>

          <section class="border-b border-border px-4 py-4">
            <h3 class="mb-2 text-sm font-semibold">
              Value against the threshold
            </h3>
            <p
              v-if="preview.failed.value"
              role="alert"
              class="text-sm text-destructive"
            >
              The chart could not be loaded.
              <button type="button" class="underline" @click="preview.retry()">
                Try again
              </button>
            </p>
            <ConditionChart
              v-else-if="metric"
              :preview="preview"
              :metric="metric"
              :stat="rule.stat"
              :comparator="rule.comparator"
              :threshold="rule.threshold"
              :min-samples="rule.minSamples"
              :episodes="items"
              testid="alert-rule-chart"
              chart-testid="alert-rule-chart"
            />
          </section>

          <section class="border-b border-border px-4 py-4">
            <div class="mb-2 flex items-baseline justify-between">
              <h3 class="text-sm font-semibold">Channels</h3>
              <RouterLink
                :to="channelsLink"
                class="text-xs text-muted-foreground hover:underline"
                >Manage channels</RouterLink
              >
            </div>
            <ul
              class="flex flex-col gap-1.5 text-sm"
              data-testid="alert-rule-channels"
            >
              <li
                v-for="c in channelTypesOf(rule.channelIds, channels)"
                :key="c.id"
                class="flex items-center gap-2"
              >
                <span
                  class="rounded-md border border-border px-1.5 py-px text-xs text-muted-foreground"
                  >{{ c.label }}</span>{{ c.name }}
              </li>
              <li
                v-if="rule.channelIds.length === 0"
                class="text-muted-foreground"
              >
                None: the rule only shows in the notifications.
              </li>
            </ul>
          </section>

          <section class="px-4 py-4" data-testid="alert-rule-sheet-episodes">
            <div class="mb-2 flex items-baseline justify-between">
              <h3 class="text-sm font-semibold">Recent episodes</h3>
              <RouterLink
                :to="{
                  path: alertsPath(projectId, 'history'),
                  query: {
                    environment: rule.environmentId,
                    episodesOf: rule.id,
                  },
                }"
                class="text-xs text-muted-foreground hover:underline"
                >All in History</RouterLink
              >
            </div>
            <p
              v-if="items.length === 0 && !episodes.isPending.value"
              class="text-sm text-muted-foreground"
            >
              No episode yet.
            </p>
            <ul v-else class="flex flex-col divide-y divide-border text-sm">
              <li
                v-for="e in items.slice(0, 5)"
                :key="e.id"
                class="grid grid-cols-[4.5rem_minmax(0,1fr)_auto] gap-2 py-1.5"
              >
                <span class="font-mono text-xs">{{ episodeState(e) }}</span>
                <time :datetime="e.startedAt" :title="e.startedAt">{{
                  now === null ? "" : episodeText(e, now)
                }}</time>
                <span class="font-mono text-xs text-muted-foreground"
                  >worst {{ value(e.worstValue) }}</span
                >
              </li>
            </ul>
          </section>
        </template>
      </QueryState>
    </SheetContent>
  </Sheet>
</template>
