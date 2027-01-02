<script setup lang="ts">
/** The state of a rule as a chip, with the one detail that state has. */
import {
  BellOff,
  CircleCheck,
  CirclePause,
  CircleSlash,
  Clock,
  TriangleAlert,
} from "@lucide/vue";
import { computed, type Component } from "vue";
import type {
  AlertsMetricBody as Metric,
  AlertsRuleBody as Rule,
} from "@/generated/api/types.gen";
import {
  checkEveryMs,
  formatAlertClock,
  isSampled,
  sampleNoun,
} from "@/lib/alerts";
import { formatCount, formatSeconds } from "@/lib/format";

const props = defineProps<{
  rule: Rule;
  metric: Metric | undefined;
  now: number | null;
}>();

const STATES: Record<
  Rule["state"],
  { icon: Component; label: string; tone: string }
> = {
  firing: { icon: TriangleAlert, label: "firing", tone: "text-destructive" },
  silenced: { icon: BellOff, label: "silenced", tone: "text-muted-foreground" },
  disabled: {
    icon: CirclePause,
    label: "disabled",
    tone: "text-muted-foreground",
  },
  no_data: {
    icon: CircleSlash,
    label: "no data",
    tone: "text-muted-foreground",
  },
  slow: { icon: Clock, label: "slow", tone: "text-warning" },
  ok: { icon: CircleCheck, label: "ok", tone: "text-success" },
};

const state = computed(() => STATES[props.rule.state]);

/** How far past its next check a slow rule is. */
function lateText(now: number): string | null {
  const { lastEvaluatedAt, windowSeconds } = props.rule;
  if (lastEvaluatedAt === null) return null;
  const late = now - Date.parse(lastEvaluatedAt) - checkEveryMs(windowSeconds);
  return late < 60_000 ? null : `check ${formatSeconds(late / 1000)} late`;
}

const detail = computed((): { text: string; at?: string } | null => {
  const { rule, metric, now } = props;
  if (now === null) return null;
  switch (rule.state) {
    case "firing":
      return rule.openSince === null
        ? null
        : {
            text: `for ${formatSeconds((now - Date.parse(rule.openSince)) / 1000)}`,
            at: rule.openSince,
          };
    case "silenced":
      return rule.silencedUntil === null
        ? { text: "until turned on" }
        : {
            text: `until ${formatAlertClock(rule.silencedUntil, now)}`,
            at: rule.silencedUntil,
          };
    case "slow": {
      const text = lateText(now);
      return text === null ? null : { text };
    }
    case "no_data":
      if (metric === undefined) return null;
      return rule.lastValue !== null && isSampled(rule.stat)
        ? {
            text: `fewer than ${formatCount(rule.minSamples)} ${sampleNoun(metric)}`,
          }
        : { text: "nothing to measure" };
    default:
      return null;
  }
});
</script>

<template>
  <div
    class="flex flex-col gap-0.5"
    data-testid="alert-rule-state"
    :data-state="rule.state"
  >
    <span
      :class="[
        'inline-flex items-center gap-1 font-mono text-xs whitespace-nowrap',
        state.tone,
      ]"
    >
      <component
        :is="state.icon"
        class="size-3.5 shrink-0"
        aria-hidden="true"
      />
      {{ state.label }}
    </span>
    <span v-if="detail" class="text-xs text-muted-foreground">
      <time v-if="detail.at" :datetime="detail.at" :title="detail.at">{{
        detail.text
      }}</time>
      <template v-else>{{ detail.text }}</template>
    </span>
  </div>
</template>
