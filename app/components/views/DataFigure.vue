<script setup lang="ts">
/**
 * One figure of a data view in its three states. `available`: the value (slot). `partial`: the
 * value plus a "partial" chip. `unavailable`: an "n/a" chip, never a 0. The definition, the
 * reason, what unlocks it and the guide link live behind the (i) popover.
 */
import type { DataStatus } from "#shared/data-views";
import InfoPopover from "@/components/views/InfoPopover.vue";
import StatusChip from "@/components/views/StatusChip.vue";

const FRAME: Record<DataStatus, string> = {
  available: "border-border",
  partial: "border-warning/50",
  unavailable: "border-dashed border-border",
};

defineProps<{
  label: string;
  status: DataStatus;
  reason: string | null;
  unlockedBy: string | null;
  docsPath: string | null;
  /** Mono code shown next to the label, e.g. `C1`. */
  code?: string;
  /** What the figure measures; shown in the popover. */
  definition?: string;
  testid: string;
}>();
</script>

<template>
  <article
    :class="['flex flex-col rounded-lg border bg-card p-4', FRAME[status]]"
    :data-testid="testid"
    :data-status="status"
  >
    <h3 class="flex items-center gap-1.5 text-sm leading-snug font-medium">
      <span class="truncate">{{ label }}</span>
      <span
        v-if="code"
        class="font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
        >{{ code }}</span
      >
      <InfoPopover
        :label="label"
        :text="reason"
        :unlocked-by="unlockedBy"
        :docs-path="docsPath"
        class="ml-auto"
      >
        <p v-if="definition" class="text-muted-foreground">{{ definition }}</p>
        <slot name="info" />
      </InfoPopover>
    </h3>

    <div v-if="status !== 'unavailable'" class="mt-2 flex flex-col gap-1">
      <slot />
      <StatusChip
        v-if="status === 'partial'"
        kind="partial"
        data-testid="figure-partial-reason"
      />
    </div>
    <p v-else class="mt-2" data-testid="figure-na">
      <span class="font-mono text-2xl font-semibold text-muted-foreground"
        >n/a</span
      >
    </p>
  </article>
</template>
