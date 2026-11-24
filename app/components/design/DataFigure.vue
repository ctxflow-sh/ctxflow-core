<script setup lang="ts">
/**
 * One figure of a data view in its three states. `available`: the value (slot). `partial`: the
 * value plus the reason it may be off. `unavailable`: "n/a", the reason, what unlocks it and the
 * guide link; the slot is not rendered, so a missing figure is never a 0.
 */
import { BookOpen, PlugZap, TriangleAlert } from "@lucide/vue";
import type { DataStatus } from "@/design/data-views";
import DocLinkedText from "@/components/views/DocLinkedText.vue";

const FRAME: Record<DataStatus, string> = {
  available: "border-border",
  partial: "border-warning/50",
  unavailable: "border-dashed border-warning/50",
};

defineProps<{
  label: string;
  status: DataStatus;
  reason: string | null;
  unlockedBy: string | null;
  docsPath: string | null;
  /** Mono code shown next to the label, e.g. `C1`. */
  code?: string;
  /** Definition line under the figure. */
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
    <h3 class="text-sm leading-snug font-medium">
      {{ label }}
      <span
        v-if="code"
        class="ml-1 font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase"
        >{{ code }}</span
      >
    </h3>

    <div v-if="status !== 'unavailable'" class="mt-3">
      <slot />
      <p
        v-if="status === 'partial'"
        class="mt-2 flex items-start gap-1.5 text-xs text-warning"
        data-testid="figure-partial-reason"
      >
        <TriangleAlert class="mt-0.5 size-3.5 shrink-0" aria-hidden="true" />
        <span
          ><span class="font-mono tracking-wider uppercase">partial</span> ·
          {{ reason }}
          <span v-if="unlockedBy" class="text-muted-foreground"
            >Unlocked by <DocLinkedText :text="unlockedBy" /> </span
          ><NuxtLink
            v-if="docsPath"
            :to="docsPath"
            class="underline underline-offset-2"
            data-testid="doc-link"
            >guide</NuxtLink
          ></span
        >
      </p>
    </div>
    <div v-else class="mt-3 flex flex-col gap-1.5" data-testid="figure-na">
      <p class="flex items-center gap-2">
        <PlugZap
          v-if="unlockedBy"
          class="size-4 shrink-0 text-warning"
          aria-hidden="true"
        />
        <span class="font-mono text-2xl font-semibold text-muted-foreground"
          >n/a</span
        >
      </p>
      <p class="text-sm text-muted-foreground" data-testid="figure-reason">
        {{ reason }}
      </p>
      <p
        v-if="unlockedBy"
        class="flex flex-wrap items-baseline gap-x-1.5 text-sm"
        data-testid="figure-unlocked-by"
      >
        <span class="text-muted-foreground">Unlocked by</span>
        <span><DocLinkedText :text="unlockedBy" /></span>
        <NuxtLink
          v-if="docsPath"
          :to="docsPath"
          class="inline-flex items-center gap-1 text-primary underline underline-offset-2"
          data-testid="doc-link"
          ><BookOpen class="size-3.5" aria-hidden="true" />guide</NuxtLink
        >
      </p>
    </div>

    <p
      v-if="definition"
      class="mt-auto pt-3 text-xs leading-relaxed text-muted-foreground"
    >
      {{ definition }}
    </p>
  </article>
</template>
