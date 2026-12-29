<script setup lang="ts">
/** Aggregate counts above the actions list: totals and calls per tool, as a strip of tiles. */
import { computed } from "vue";
import KpiStrip from "@/components/views/KpiStrip.vue";
import KpiTile from "@/components/views/KpiTile.vue";
import { toolLabel } from "@/lib/operation-text";
import type { AnalyticsActionsSummaryBody as ActionsSummary } from "@/generated/api/types.gen";

const props = defineProps<{ summary: ActionsSummary }>();
const peak = computed(() =>
  Math.max(1, ...props.summary.byTool.map((t) => t.calls)),
);
</script>

<template>
  <KpiStrip :cols="5" data-testid="actions-summary">
    <KpiTile
      title="Tool calls"
      :value="summary.totals.calls"
      sub="all calls in range, attributed or not"
      testid="stat-tile"
      title-testid="stat-label"
      value-testid="stat-value"
    />
    <KpiTile
      title="Failed"
      :value="summary.totals.failures"
      :tone="summary.totals.failures > 0 ? 'failed' : 'neutral'"
      :sub="`${summary.totals.calls - summary.totals.failures} succeeded`"
      testid="stat-tile"
      title-testid="stat-label"
      value-testid="stat-value"
    />
    <KpiTile
      title="End users"
      class="sm:col-span-2 lg:col-span-1"
      :value="summary.users"
      sub="with at least one call"
      testid="stat-tile"
      title-testid="stat-label"
      value-testid="stat-value"
    />
    <div
      class="min-w-0 border-r border-b border-border bg-background px-4 py-3 sm:col-span-2"
      data-testid="actions-by-tool"
    >
      <p class="mb-1.5 text-xs text-muted-foreground">Calls per tool</p>
      <ul class="flex max-h-24 flex-col gap-1 overflow-y-auto">
        <li
          v-for="t in summary.byTool"
          :key="t.toolName"
          class="grid grid-cols-[8rem_1fr_auto] items-center gap-2 text-xs"
        >
          <code class="truncate font-mono">{{ toolLabel(t.toolName) }}</code>
          <div
            class="h-1.5 overflow-hidden rounded-full bg-muted"
            aria-hidden="true"
          >
            <div
              class="h-full rounded-full bg-primary"
              :style="{ width: `${(t.calls / peak) * 100}%` }"
            />
          </div>
          <span class="min-w-14 text-right tabular-nums">
            {{ t.calls
            }}<span v-if="t.failures > 0" class="text-destructive">
              · {{ t.failures }} failed</span
            >
          </span>
        </li>
      </ul>
    </div>
  </KpiStrip>
</template>
