<script setup lang="ts">
/**
 * Month usage against the quota. Not dismissable: no close button and no prop to hide it. Shows
 * nothing below the quota; over the quota it warns (data is still stored); over the hard cap it
 * is destructive (ingest answers 429). Presentational: the layout feeds it the usage.
 */
import { computed } from "vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Progress } from "@/components/ui/progress";
import { formatDay } from "@/lib/format";
import type { QuotaUsage } from "@/lib/quota-usage";

const props = defineProps<{ usage: QuotaUsage }>();

const state = computed<"ok" | "over-quota" | "over-cap">(() => {
  const { hardCap } = props.usage;
  if (hardCap !== null && props.usage.spans >= hardCap) return "over-cap";
  return props.usage.spans > props.usage.quota ? "over-quota" : "ok";
});
const nf = new Intl.NumberFormat("en-US");
/** The bar ends at the hard cap, or at the quota when there is no cap. */
const scale = computed(() => props.usage.hardCap ?? props.usage.quota);
const percent = computed(() =>
  Math.min(100, (props.usage.spans / scale.value) * 100),
);
/** Full figures of the bar, for screen readers and the tooltip. */
const detail = computed(
  () =>
    `${nf.format(props.usage.spans)} spans this month · quota ${nf.format(props.usage.quota)}` +
    (props.usage.hardCap !== null
      ? ` · hard cap ${nf.format(props.usage.hardCap)}`
      : ""),
);
const quotaTick = computed(() => (props.usage.quota / scale.value) * 100);
</script>

<template>
  <Alert
    v-if="state !== 'ok'"
    :variant="state === 'over-cap' ? 'destructive' : 'default'"
    :status="state === 'over-cap' ? 'destructive' : 'warning'"
    :class="[
      'flex min-h-8 flex-wrap items-center gap-x-3 gap-y-0 rounded-none border-x-0 border-t-0 px-4 py-1 text-[13px]',
      state === 'over-cap' ? 'border-destructive/50' : 'border-warning/50',
    ]"
    :data-testid="`volume-banner-${state}`"
  >
    <div class="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2">
      <AlertTitle class="line-clamp-none min-h-0 font-medium">
        <template v-if="state === 'over-cap'"
          >Ingest is paused: <code class="font-mono">/v1/traces</code> answers
          429 until {{ formatDay(usage.resetsAt) }}</template
        >
        <template v-else>You are over this month's span quota</template>
      </AlertTitle>
      <AlertDescription class="block text-[13px]">
        <template v-if="state === 'over-cap'"
          >Hard cap of {{ nf.format(usage.hardCap ?? 0) }} spans reached.
          Nothing new is stored; collectors should retry later.</template
        >
        <template v-else
          >Data is still stored.
          <template v-if="usage.hardCap !== null"
            >At {{ nf.format(usage.hardCap) }} spans, ingest answers 429 until
            {{ formatDay(usage.resetsAt) }}.</template
          ></template
        >
      </AlertDescription>
    </div>
    <div class="flex shrink-0 items-center gap-2">
      <div class="relative w-24" :title="detail">
        <Progress
          :model-value="percent"
          :aria-label="detail"
          :class="[
            'h-1.5',
            state === 'over-cap'
              ? 'bg-destructive/20 [&_[data-slot=progress-indicator]]:bg-destructive'
              : 'bg-warning/20 [&_[data-slot=progress-indicator]]:bg-warning',
          ]"
        />
        <span
          v-if="usage.hardCap !== null"
          class="absolute top-[-3px] h-3 w-px bg-foreground/60"
          :style="{ left: `${quotaTick}%` }"
          aria-hidden="true"
        />
      </div>
      <p class="font-mono text-xs tabular-nums text-muted-foreground">
        <span class="text-foreground">{{ nf.format(usage.spans) }}</span>
        / {{ nf.format(scale) }}
      </p>
    </div>
  </Alert>
</template>
