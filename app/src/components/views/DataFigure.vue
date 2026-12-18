<script setup lang="ts">
/**
 * One figure of a data view in its three states. `available`: the value (slot). `partial`: the
 * value plus a "partial" chip. `unavailable`: an "n/a" chip, never a 0. The definition, the
 * reason, what unlocks it and the guide link live behind the (i) popover.
 */
import type { AnalyticsFigureBodyInt } from "@/generated/api/types.gen";
import InfoPopover from "@/components/views/InfoPopover.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import StatusChip from "@/components/views/StatusChip.vue";

/** Whether a figure has its value, part of it, or none. */
type DataStatus = AnalyticsFigureBodyInt["status"];

const FRAME: Record<DataStatus, string> = {
  available: "border-border",
  partial: "border-warning/50",
  unavailable: "border-dashed border-border",
};

const props = defineProps<{
  label: string;
  status: DataStatus;
  reason: string | null;
  unlockedBy: string | null;
  docsPath: string | null;
  /** What the figure measures; shown in the popover. */
  definition?: string;
  testid: string;
  /** What the "unavailable" state says in place of the value (default "n/a"). */
  unavailableText?: string;
  /** Flat section with a panel header, for a workspace grid, instead of a bordered card. */
  panel?: boolean;
}>();
</script>

<template>
  <article
    :class="
      panel
        ? 'flex min-w-0 flex-col bg-background'
        : ['flex flex-col rounded-lg border bg-card p-4', FRAME[status]]
    "
    :data-testid="testid"
    :data-status="status"
  >
    <PanelHeader v-if="panel" :title="label">
      <InfoPopover
        :label="label"
        :text="reason"
        :unlocked-by="unlockedBy"
        :docs-path="docsPath"
      >
        <p v-if="definition" class="text-muted-foreground">{{ definition }}</p>
        <slot name="info" />
      </InfoPopover>
    </PanelHeader>
    <h3
      v-else
      class="flex items-center gap-1.5 text-sm leading-snug font-medium"
    >
      <span class="truncate">{{ label }}</span>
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

    <div
      v-if="status !== 'unavailable'"
      :class="['flex flex-col gap-1', panel ? 'flex-1 px-3.5 py-3' : 'mt-2']"
    >
      <slot />
      <StatusChip
        v-if="status === 'partial'"
        kind="partial"
        data-testid="figure-partial-reason"
      />
    </div>
    <p v-else :class="panel ? 'px-3.5 py-3' : 'mt-2'" data-testid="figure-na">
      <span class="font-mono text-2xl font-semibold text-muted-foreground">{{
        props.unavailableText ?? "n/a"
      }}</span>
    </p>
  </article>
</template>
