<script setup lang="ts">
/**
 * Month usage against the quota. Not dismissable: no close button and no prop to hide it. Shows
 * nothing below the quota; over the quota it warns (data is still stored); over the hard cap it
 * is destructive (ingest answers 429). Presentational: the layout feeds it the usage.
 */
import { computed } from "vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Progress } from "@/components/ui/progress";
import type { VolumeUsage } from "@/lib/account-data";
import { formatDay } from "@/lib/format";

const props = defineProps<{ usage: VolumeUsage }>();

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
const quotaTick = computed(() => (props.usage.quota / scale.value) * 100);
</script>

<template>
  <Alert
    v-if="state !== 'ok'"
    :variant="state === 'over-cap' ? 'destructive' : 'default'"
    :status="state === 'over-cap' ? 'destructive' : 'warning'"
    :class="
      state === 'over-cap' ? 'border-destructive/50' : 'border-warning/50'
    "
    :data-testid="`volume-banner-${state}`"
  >
    <AlertTitle class="font-medium">
      <template v-if="state === 'over-cap'"
        >Ingest is paused: <code class="font-mono">/v1/traces</code> answers 429
        until {{ formatDay(usage.resetsAt) }}</template
      >
      <template v-else>You are over this month's span quota</template>
    </AlertTitle>
    <AlertDescription class="gap-2">
      <p>
        <template v-if="state === 'over-cap'"
          >You reached the hard cap of
          {{ nf.format(usage.hardCap ?? 0) }} spans. Nothing new is stored and
          your collectors should retry later. What is already stored
          stays.</template
        >
        <template v-else
          >Data is still stored.
          <template v-if="usage.hardCap !== null"
            >If usage reaches {{ nf.format(usage.hardCap) }} spans, ingest
            answers 429 until the month resets on
            {{ formatDay(usage.resetsAt) }}.</template
          ></template
        >
      </p>
      <div class="flex w-full flex-col gap-1.5 pt-1">
        <div class="relative">
          <Progress
            :model-value="percent"
            :aria-label="`${nf.format(usage.spans)} of ${nf.format(scale)} spans this month`"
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
          spans this month · quota {{ nf.format(usage.quota)
          }}<template v-if="usage.hardCap !== null">
            · hard cap {{ nf.format(usage.hardCap) }}</template
          >
        </p>
      </div>
    </AlertDescription>
  </Alert>
</template>
