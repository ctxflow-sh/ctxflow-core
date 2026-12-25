<script setup lang="ts">
/**
 * One figure of a {@link KpiStrip}: title, (i), the value in its state colour, one sub-line (a link when
 * a list stands behind the count) and an optional thin ratio bar. A tile that cannot be measured says
 * so instead of showing a 0. Test ids of the parts can be set so a caller keeps its own.
 */
import { RouterLink } from "vue-router";
import { ArrowRight } from "@lucide/vue";
import Pulse from "@/components/views/Pulse.vue";
import type { RouteLocationRaw } from "vue-router";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { TONE_BAR, TONE_TEXT, type StateTone } from "@/lib/state-tone";

withDefaults(
  defineProps<{
    title: string;
    /** The figure; absent while `unavailable`. */
    value?: string | number;
    tone?: StateTone;
    /** `compact`: less padding and a smaller figure, for a wide, short panel. */
    size?: "default" | "compact";
    /** One line under the figure, e.g. "12 of 61 chunks". */
    sub?: string;
    /** The figure cannot be computed: the reason of the server instead of a value, never a 0. */
    unavailable?: { reason: string | null };
    /** What unlocks the figure; shown in the (i). */
    unlockedBy?: string | null;
    /** The figure is on its way: its place pulses, the title and the (i) stay. */
    pending?: boolean;
    /** Its read failed: says so and offers `retry`. */
    failed?: boolean;
    /** Another block of the same failed read announces it: no alert here. */
    quiet?: boolean;
    /**
     * Keep one height for every state (value, not measured, pending, failed), so the tile does not move
     * when its figure lands. The reason of a figure that is not measured stays on one line.
     */
    steady?: boolean;
    /** Opt-in: write the reason of an `unavailable` figure under "Not measured here." (and not in the (i)). */
    showReason?: boolean;
    /** The list behind the count; makes `sub` a link. */
    to?: RouteLocationRaw;
    /** The accessible name of that link, when `sub` alone does not say what it leads to. */
    linkLabel?: string;
    /** 0..1, drawn as a bar; no bar when absent. */
    ratio?: number;
    /** Text of the (i); the `info` slot adds to it. No (i) when neither is given. */
    info?: string;
    /** Guide link shown in the (i). */
    docsPath?: string | null;
    testid?: string;
    titleTestid?: string;
    valueTestid?: string;
    drilldownTestid?: string;
  }>(),
  {
    tone: "neutral",
    size: "default",
    testid: "kpi-tile",
    titleTestid: "card-title",
    valueTestid: "card-value",
    drilldownTestid: "card-drilldown",
  },
);
defineEmits<{ retry: [] }>();
</script>

<template>
  <article
    :class="[
      'relative flex min-w-0 flex-col border-r border-b border-border bg-background',
      size === 'compact' ? 'px-3.5 py-1.5' : 'px-4 py-3',
      unavailable && 'border-dashed',
    ]"
    :data-testid="testid"
    :data-tone="tone"
    :data-status="unavailable ? 'unavailable' : 'available'"
  >
    <InfoPopover
      v-if="
        info ||
        $slots.info ||
        unlockedBy ||
        (unavailable?.reason && !showReason)
      "
      :label="title"
      :text="info"
      :docs-path="docsPath"
      :unlocked-by="unlockedBy"
      class="absolute top-2 right-2.5"
      :testid="`${testid}-info`"
    >
      <slot name="info" />
      <p
        v-if="unavailable?.reason && !showReason"
        data-testid="unavailable-reason"
      >
        {{ unavailable.reason }}
      </p>
    </InfoPopover>
    <h3 class="truncate pr-6 text-xs text-muted-foreground">
      <span :data-testid="titleTestid">{{ title }}</span>
    </h3>
    <div
      :class="
        steady &&
        (ratio === undefined ? 'min-h-[3.125rem]' : 'min-h-[3.875rem]')
      "
    >
      <template v-if="failed">
        <div :role="quiet ? undefined : 'alert'" data-testid="view-error">
          <p class="mt-1 text-sm text-destructive">Could not load.</p>
          <button
            type="button"
            class="rounded-sm text-xs text-primary underline-offset-2 outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
            data-testid="view-error-retry"
            @click="$emit('retry')"
          >
            Try again
          </button>
        </div>
      </template>
      <template v-else-if="pending">
        <div data-testid="tile-placeholder">
          <p class="mt-0.5 text-2xl"><Pulse class="w-[46%]" /></p>
          <p class="text-xs"><Pulse class="w-[70%]" /></p>
          <div
            v-if="ratio !== undefined"
            class="mt-2 h-1 rounded-full bg-muted"
            aria-hidden="true"
          />
        </div>
      </template>
      <template v-else-if="unavailable">
        <p
          class="mt-1 text-sm text-muted-foreground"
          :data-testid="`${testid}-unavailable`"
        >
          Not measured here.
        </p>
        <p
          v-if="showReason && unavailable.reason"
          class="mt-0.5 text-xs text-muted-foreground"
          :class="steady && 'truncate'"
          :title="steady ? unavailable.reason : undefined"
          data-testid="unavailable-reason"
        >
          {{ unavailable.reason }}
        </p>
        <!-- What else explains the missing figure. -->
        <slot name="note" />
      </template>
      <template v-else>
        <p
          :class="[
            'truncate font-semibold tabular-nums',
            size === 'compact'
              ? 'text-base tracking-[-0.01em]'
              : 'mt-0.5 text-2xl tracking-[-0.02em]',
            tone === 'neutral' ? 'text-foreground' : TONE_TEXT[tone],
          ]"
          :data-testid="valueTestid"
        >
          {{ value }}
        </p>
        <RouterLink
          v-if="to && sub"
          :to="to"
          class="flex w-fit max-w-full items-center gap-1 truncate text-xs text-primary underline-offset-2 hover:underline"
          :aria-label="linkLabel"
          :data-testid="drilldownTestid"
          >{{ sub }}<ArrowRight class="size-3 shrink-0" aria-hidden="true"
        /></RouterLink>
        <p
          v-else-if="sub"
          class="truncate text-xs text-muted-foreground tabular-nums"
        >
          {{ sub }}
        </p>
        <div
          v-if="ratio !== undefined"
          class="mt-2 h-1 overflow-hidden rounded-full bg-muted"
          aria-hidden="true"
        >
          <div
            class="h-full rounded-full"
            :class="tone === 'neutral' ? 'bg-foreground/50' : TONE_BAR[tone]"
            :style="{ width: `${Math.round(ratio * 100)}%` }"
          />
        </div>
      </template>
    </div>
  </article>
</template>
