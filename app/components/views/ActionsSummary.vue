<script setup lang="ts">
/** Aggregate counts above the actions list: totals and calls per tool. */
import StatTile from "@/components/views/StatTile.vue";
import type { ActionsSummary } from "@/components/views/types";

const props = defineProps<{ summary: ActionsSummary }>();
const peak = computed(() =>
  Math.max(...props.summary.byTool.map((t) => t.total)),
);
</script>

<template>
  <div
    class="grid gap-4 lg:grid-cols-[repeat(3,minmax(0,1fr))_2fr]"
    data-testid="actions-summary"
  >
    <StatTile
      label="Tool calls"
      :value="summary.total"
      hint="by end users, in range"
    />
    <StatTile
      label="Failed"
      :value="summary.failed"
      :tone="summary.failed > 0 ? 'danger' : 'default'"
      :hint="`${summary.total - summary.failed} ok`"
    />
    <StatTile
      label="End users"
      :value="summary.users"
      hint="with at least one call"
    />
    <div
      class="rounded-lg border border-border bg-card p-4"
      data-testid="actions-by-tool"
    >
      <p class="mb-2 text-xs text-muted-foreground">Calls per tool</p>
      <ul class="flex flex-col gap-1.5">
        <li
          v-for="t in summary.byTool"
          :key="t.toolName"
          class="grid grid-cols-[9.5rem_1fr_auto] items-center gap-2 text-xs"
        >
          <code class="truncate font-mono">{{ t.toolName }}</code>
          <div
            class="h-1.5 overflow-hidden rounded-full bg-muted"
            aria-hidden="true"
          >
            <div
              class="h-full rounded-full bg-primary"
              :style="{ width: `${(t.total / peak) * 100}%` }"
            />
          </div>
          <span class="w-14 text-right tabular-nums">
            {{ t.total
            }}<span v-if="t.failed > 0" class="text-destructive">
              · {{ t.failed }} failed</span
            >
          </span>
        </li>
      </ul>
    </div>
  </div>
</template>
