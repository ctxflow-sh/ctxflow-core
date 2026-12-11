<script setup lang="ts">
/**
 * M13 card: 2-3-word title, (i), one big figure in its state colour, one sub-line (a link when
 * there is a list behind the count) and a thin bar. Everything else lives behind the (i).
 */
import { ArrowRight } from "@lucide/vue";
import { plainCodes } from "@/lib/signals";
import type { RouteLocationRaw } from "vue-router";
import InfoPopover from "@/components/views/InfoPopover.vue";
import { TONE_BAR, TONE_TEXT, type StateTone } from "@/lib/state-tone";

defineProps<{
  title: string;
  /** The figure; absent while `unavailable`. */
  value?: string;
  tone: StateTone;
  /** One line: the count behind the figure, e.g. "12 of 61 chunks". */
  sub?: string;
  /** The figure cannot be computed: the reason of the server instead of a value, never a 0. */
  unavailable?: { reason: string | null };
  /** The filtered list behind the count; absent when there is none. */
  to?: RouteLocationRaw;
  /** 0..1, drawn as the bar. */
  ratio?: number;
  size?: "lg" | "sm";
  testid: string;
}>();
</script>

<template>
  <article
    class="flex flex-col rounded-lg border bg-card"
    :class="[
      size === 'sm' ? 'p-3.5' : 'p-4 sm:p-5',
      unavailable
        ? 'border-dashed border-muted-foreground/40'
        : 'border-border',
    ]"
    :data-testid="testid"
    :data-tone="tone"
    :data-status="unavailable ? 'unavailable' : 'available'"
  >
    <h3 class="flex items-center gap-1.5 text-sm font-medium">
      <span data-testid="card-title">{{ title }}</span>
      <InfoPopover :label="title" class="ml-auto" :testid="`${testid}-info`">
        <slot name="info" />
        <p v-if="unavailable?.reason" data-testid="unavailable-reason">
          {{ plainCodes(unavailable.reason) }}
        </p>
      </InfoPopover>
    </h3>
    <p
      v-if="unavailable"
      class="mt-3 text-sm text-muted-foreground"
      :data-testid="`${testid}-unavailable`"
    >
      Not measured here.
    </p>
    <template v-else>
      <p
        :class="[
          'font-semibold tracking-[-0.02em] tabular-nums',
          size === 'sm' ? 'mt-1 text-2xl' : 'mt-3 text-3xl sm:text-4xl',
          tone === 'neutral' ? 'text-foreground' : TONE_TEXT[tone],
        ]"
        data-testid="card-value"
      >
        {{ value }}
      </p>
      <NuxtLink
        v-if="to"
        :to="to"
        class="mt-1 inline-flex w-fit items-center gap-1 text-sm text-primary underline-offset-2 hover:underline"
        data-testid="card-drilldown"
        >{{ sub }}<ArrowRight class="size-3.5" aria-hidden="true"
      /></NuxtLink>
      <p v-else class="mt-1 text-sm text-muted-foreground tabular-nums">
        {{ sub }}
      </p>
      <div :class="['mt-auto', size === 'sm' ? 'pt-3' : 'pt-4']">
        <div
          class="h-1 overflow-hidden rounded-full bg-muted"
          aria-hidden="true"
        >
          <div
            class="h-full rounded-full"
            :class="tone === 'neutral' ? 'bg-foreground/50' : TONE_BAR[tone]"
            :style="{ width: `${Math.round((ratio ?? 0) * 100)}%` }"
          />
        </div>
      </div>
    </template>
  </article>
</template>
