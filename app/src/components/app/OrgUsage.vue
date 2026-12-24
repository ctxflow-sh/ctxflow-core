<script setup lang="ts">
/** The span usage of the month of the active organization, against its quota and hard cap (`GET /api/v1/usage`). */
import { computed } from "vue";
import UsageBar from "@/components/app/UsageBar.vue";
import { Skeleton } from "@/components/ui/skeleton";
import SettingsRow from "@/components/views/SettingsRow.vue";
import { formatDay } from "@/lib/format";
import type { InstanceUsageBody } from "@/generated/api/types.gen";

const props = defineProps<{
  /** Month usage; `null` while it loads or when it failed. */
  usage?: InstanceUsageBody | null;
  usageState?: "loading" | "error" | "ready" | "no-organization";
}>();

const emit = defineEmits<{ retry: [] }>();

const nf = new Intl.NumberFormat("en-US");
const u = computed(() => props.usage ?? null);
const capped = computed(
  () =>
    u.value !== null &&
    !u.value.metered &&
    u.value.hardCap !== null &&
    u.value.spans >= u.value.hardCap,
);
const overage = computed(() =>
  u.value !== null && u.value.metered && u.value.quota !== null
    ? Math.max(0, u.value.spans - u.value.quota)
    : 0,
);
/** Where the bar is full: the hard cap, else the quota, else (metered over quota) the spans. */
const barScale = computed(() => {
  const v = u.value;
  if (v === null || v.quota === null) return 0;
  if (v.metered) return Math.max(v.spans, v.quota);
  return v.hardCap ?? v.quota;
});
/** Not metered, `warnAt` reached and still below the quota: the early warning. */
const nearCap = computed(() => {
  const v = u.value;
  return (
    v !== null &&
    !v.metered &&
    v.quota !== null &&
    v.warnAt !== null &&
    v.spans >= v.warnAt &&
    v.spans <= v.quota
  );
});
const barTone = computed(() => {
  const v = u.value;
  if (v === null || v.quota === null || v.metered) return "primary";
  if (capped.value) return "destructive";
  return v.spans > v.quota || nearCap.value ? "warning" : "primary";
});
const usageMode = computed(() => {
  if (capped.value) return "capped";
  if (overage.value > 0) return "overage";
  return nearCap.value ? "warn" : "normal";
});
const barLabel = computed(() => {
  const v = u.value;
  if (v === null || v.quota === null) return "";
  return `${nf.format(v.spans)} spans this month · ${v.metered ? "included" : "quota"} ${nf.format(v.quota)}`;
});
</script>

<template>
  <div data-testid="org-usage">
    <SettingsRow
      label="Spans this month"
      data-testid="org-plan-usage"
      :data-state="usageMode"
    >
      <Skeleton v-if="usageState === 'loading'" class="h-4 w-48" />
      <p
        v-else-if="usageState === 'no-organization'"
        class="text-sm text-muted-foreground"
      >
        No organization is selected.
      </p>
      <p
        v-else-if="usageState === 'error' || u === null"
        class="text-sm text-muted-foreground"
      >
        Usage is not available.
        <button
          type="button"
          class="text-primary underline-offset-4 hover:underline"
          data-testid="org-plan-usage-retry"
          @click="emit('retry')"
        >
          Try again
        </button>
      </p>
      <p v-else-if="u.quota === null" class="text-sm text-muted-foreground">
        <span class="font-mono text-foreground">{{ nf.format(u.spans) }}</span>
        spans so far. No span limit.
      </p>
      <div v-else class="flex flex-col gap-1.5">
        <UsageBar
          class="w-full max-w-64"
          :spans="u.spans"
          :scale="barScale"
          :tone="barTone"
          :mark="
            !u.metered && u.hardCap !== null && u.hardCap !== u.quota
              ? u.quota
              : null
          "
          :included="u.metered ? u.quota : null"
          :label="barLabel"
        />
        <p class="flex flex-wrap gap-x-3 text-sm text-muted-foreground">
          <span v-if="u.metered && overage > 0"
            ><span class="font-mono text-foreground">{{
              nf.format(u.spans)
            }}</span>
            spans,
            <span class="font-mono text-foreground">{{
              nf.format(u.quota)
            }}</span>
            included</span
          >
          <span v-else
            ><span class="font-mono text-foreground">{{
              nf.format(u.spans)
            }}</span>
            of
            <span class="font-mono text-foreground">{{
              nf.format(u.quota)
            }}</span>
            {{ u.metered ? "included" : "spans" }}</span
          >
          <span v-if="!u.metered && u.hardCap !== null"
            >Hard cap:
            <span class="font-mono text-foreground">{{
              nf.format(u.hardCap)
            }}</span></span
          >
          <span>Resets on {{ formatDay(u.resetsAt) }}</span>
        </p>
        <p
          v-if="capped"
          class="text-sm text-destructive"
          data-testid="org-plan-usage-capped"
        >
          Ingest is paused until {{ formatDay(u.resetsAt) }}.
        </p>
      </div>
    </SettingsRow>
    <SettingsRow
      v-if="u !== null && u.metered && overage > 0"
      label="Overage"
      description="Spans above the included volume this month."
    >
      <p class="text-sm text-muted-foreground">
        <span
          class="font-mono text-foreground"
          data-testid="org-plan-overage"
          >{{ nf.format(overage) }}</span
        >
        spans over the included volume. Billed by the license server.
      </p>
    </SettingsRow>
  </div>
</template>
