<script setup lang="ts">
/**
 * Month usage against the quota. Shows nothing far below it. Near the cap it warns early (`warnAt`,
 * info); over the quota it warns (data is still stored); at the hard cap it is destructive (ingest
 * answers 429); a metered plan over its quota gets an info notice (billed as overage, ingest keeps
 * running). Not dismissable, except the metered notice (until the next month, per organization).
 * Presentational: the layout feeds it the usage.
 */
import { X } from "@lucide/vue";
import { useStorage } from "@vueuse/core";
import { computed } from "vue";
import UsageBar from "@/components/app/UsageBar.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { formatDay } from "@/lib/format";
import type { QuotaUsage } from "@/lib/quota-usage";

const props = defineProps<{
  usage: QuotaUsage;
  /** Active organization: the overage dismissal is remembered per organization and month. */
  orgId?: string | null;
}>();

const emit = defineEmits<{ action: [] }>();

type State = "ok" | "warn" | "over-quota" | "over-cap" | "overage";
const state = computed<State>(() => {
  const { spans, quota, hardCap, metered, warnAt } = props.usage;
  if (metered) return spans > quota ? "overage" : "ok";
  if (hardCap !== null && spans >= hardCap) return "over-cap";
  if (spans > quota) return "over-quota";
  return warnAt !== null && spans >= warnAt ? "warn" : "ok";
});

const dismissed = useStorage(
  () => `volume-overage-dismissed:${props.orgId ?? ""}:${props.usage.month}`,
  false,
  undefined,
  { writeDefaults: false },
);
/** Closes the metered notice and gives focus to the main region, as the skip link does. */
function dismiss(): void {
  dismissed.value = true;
  document.getElementById("main-content")?.focus();
}
const visible = computed(
  () => state.value !== "ok" && !(state.value === "overage" && dismissed.value),
);

const nf = new Intl.NumberFormat("en-US");
/** The bar ends at the hard cap, or at the quota when there is no cap. Metered: at the spans. */
const scale = computed(() =>
  state.value === "overage"
    ? props.usage.spans
    : (props.usage.hardCap ?? props.usage.quota),
);
const overage = computed(() =>
  Math.max(0, props.usage.spans - props.usage.quota),
);
/** The cap is the quota itself: no separate mark and the copy says "Quota". */
const capIsQuota = computed(() => props.usage.hardCap === props.usage.quota);
const TONE: Record<State, "primary" | "warning" | "destructive"> = {
  ok: "primary",
  warn: "primary",
  overage: "primary",
  "over-quota": "warning",
  "over-cap": "destructive",
};
const STATUS: Record<State, "info" | "warning" | "destructive"> = {
  ok: "info",
  warn: "info",
  overage: "info",
  "over-quota": "warning",
  "over-cap": "destructive",
};
/** Full figures of the bar, for screen readers and the tooltip. */
const detail = computed(
  () =>
    `${nf.format(props.usage.spans)} spans this month · ` +
    (props.usage.metered ? "included " : "quota ") +
    nf.format(props.usage.quota) +
    (props.usage.hardCap !== null && !capIsQuota.value
      ? ` · hard cap ${nf.format(props.usage.hardCap)}`
      : ""),
);
const borderClass = computed(
  () =>
    ({
      "over-cap": "border-destructive/50",
      "over-quota": "border-warning/50",
      warn: "border-primary/40",
      overage: "border-primary/40",
      ok: "",
    })[state.value],
);
</script>

<template>
  <Alert
    v-if="visible"
    :variant="state === 'over-cap' ? 'destructive' : 'default'"
    :status="STATUS[state]"
    :class="[
      'flex min-h-8 flex-wrap items-center gap-x-3 gap-y-0 rounded-none border-x-0 border-t-0 px-4 py-1 text-[13px]',
      borderClass,
    ]"
    :data-testid="`volume-banner-${state}`"
  >
    <div class="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2">
      <AlertTitle class="line-clamp-none min-h-0 font-medium">
        <template v-if="state === 'over-cap'"
          >Ingest is paused: <code class="font-mono">/v1/traces</code> answers
          429 until {{ formatDay(usage.resetsAt) }}</template
        >
        <template v-else-if="state === 'overage'"
          >You are over the included volume</template
        >
        <template v-else-if="state === 'warn'"
          >You are close to this month's span quota</template
        >
        <template v-else>You are over this month's span quota</template>
      </AlertTitle>
      <AlertDescription class="block text-[13px]">
        <template v-if="state === 'over-cap'"
          >{{ capIsQuota ? "Quota" : "Hard cap" }} of
          {{ nf.format(usage.hardCap ?? 0) }} spans reached. Nothing new is
          stored; collectors should retry later.</template
        >
        <template v-else-if="state === 'overage'"
          >{{ nf.format(overage) }} spans over the
          {{ nf.format(usage.quota) }} included this month are billed as
          overage. Ingest keeps running.</template
        >
        <template v-else-if="state === 'warn'"
          >{{ nf.format(usage.spans) }} of {{ nf.format(usage.quota) }} spans
          used. The quota resets on {{ formatDay(usage.resetsAt) }}.<template
            v-if="usage.hardCap !== null"
          >
            At {{ nf.format(usage.hardCap) }} spans, ingest answers
            429.</template
          ></template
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
      <UsageBar
        class="w-24"
        :spans="usage.spans"
        :scale="scale"
        :tone="TONE[state]"
        :mark="
          state === 'overage' || usage.hardCap === null || capIsQuota
            ? null
            : usage.quota
        "
        :included="state === 'overage' ? usage.quota : null"
        :label="detail"
      />
      <p class="font-mono text-xs tabular-nums text-muted-foreground">
        <span class="text-foreground">{{ nf.format(usage.spans) }}</span>
        / {{ nf.format(state === "overage" ? usage.quota : scale) }}
      </p>
      <Button
        size="sm"
        variant="outline"
        class="h-6 px-2 text-xs"
        data-testid="volume-banner-action"
        @click="emit('action')"
      >
        View plan
      </Button>
      <Button
        v-if="state === 'overage'"
        size="icon"
        variant="ghost"
        class="size-6"
        aria-label="Dismiss until next month"
        data-testid="volume-banner-overage-dismiss"
        @click="dismiss"
      >
        <X />
      </Button>
    </div>
  </Alert>
</template>
