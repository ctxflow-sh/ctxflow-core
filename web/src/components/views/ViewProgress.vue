<script setup lang="ts">
/**
 * A slow read, said plainly: what it reads, how many of its reads are done (when there are
 * several), how long it has run and a way out. After a long wait it also says the user can
 * leave the page.
 */

import { ref, computed, watch } from "vue";
import { Loader2Icon } from "@lucide/vue";
import { Button } from "@/components/ui/button";

/** What the card shows; null while the wait is short (the card is not drawn). */
interface ProgressCard {
  /** "Reading the last 90 days…" */
  step: string;
  loaded: number;
  total: number;
  /** Seconds the read has run. */
  seconds: number;
  /** The user may leave: the read keeps going and says when it is done. */
  background: boolean;
  /** There is a range to come back to. */
  cancellable: boolean;
}

const props = defineProps<{ card: ProgressCard | null }>();
defineEmits<{ cancel: [] }>();

/** The text of the status, updated every 5 s so a screen reader is not interrupted all the time. */
const announced = ref(props.card?.seconds ?? 0);
watch(
  () => props.card?.seconds ?? 0,
  (now) => {
    if (now < announced.value || now - announced.value >= 5) {
      announced.value = now;
    }
  },
);
const many = computed(() => (props.card?.total ?? 0) > 1);
const ratio = computed(() =>
  props.card !== null && many.value
    ? props.card.loaded / props.card.total
    : null,
);
</script>

<template>
  <div
    v-if="card"
    class="mb-4 rounded-lg border border-border bg-card p-4"
    data-testid="view-progress"
  >
    <div class="flex items-center gap-3">
      <Loader2Icon
        class="size-4 shrink-0 animate-spin text-muted-foreground motion-reduce:animate-none"
        aria-hidden="true"
      />
      <div class="min-w-0 flex-1" role="status">
        <p class="text-sm font-medium" data-testid="view-progress-step">
          {{ card.step }}
        </p>
        <p class="text-xs text-muted-foreground tabular-nums">
          <span v-if="many" data-testid="view-progress-count"
            >{{ card.loaded }} of {{ card.total }} loaded ·
          </span>
          {{ announced }} s
        </p>
      </div>
      <Button
        v-if="card.cancellable"
        variant="outline"
        size="sm"
        data-testid="view-progress-cancel"
        @click="$emit('cancel')"
      >
        Cancel
      </Button>
    </div>
    <div
      class="mt-3 h-1 overflow-hidden rounded-full bg-primary/15"
      role="progressbar"
      aria-label="Loading progress"
      :aria-valuemin="ratio === null ? undefined : 0"
      :aria-valuemax="ratio === null ? undefined : card.total"
      :aria-valuenow="ratio === null ? undefined : card.loaded"
    >
      <div
        v-if="ratio !== null"
        class="h-full bg-primary transition-[width] duration-300 motion-reduce:transition-none"
        :style="{ width: `${Math.max(ratio * 100, 4)}%` }"
      />
      <div
        v-else
        class="loading-bar-run h-full w-1/3 bg-primary motion-reduce:w-full motion-reduce:animate-none motion-reduce:opacity-45"
      />
    </div>
    <p
      v-if="card.background"
      class="mt-3 text-xs text-muted-foreground"
      data-testid="view-progress-background"
    >
      You can leave this page. It keeps loading and we tell you when it is
      ready.
    </p>
  </div>
</template>
