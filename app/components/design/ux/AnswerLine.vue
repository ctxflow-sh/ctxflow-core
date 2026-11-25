<script setup lang="ts">
/**
 * The answer in one line (M2): tokens and how many scored chunks overlap it, with one segment
 * per chunk. The method, the threshold and the caveat live in the (i). The model shows only
 * when it is known.
 */
import { Bot } from "@lucide/vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import type { TurnView } from "@/design/ux-p2";

const props = defineProps<{ turn: TurnView }>();

const items = computed(() => props.turn.usage?.items ?? []);
const used = computed(() => items.value.filter((i) => i.used).length);
const provisional = computed(
  () =>
    props.turn.usage !== null &&
    props.turn.usage.assessments > 0 &&
    !props.turn.usage.complete,
);
const fmt = new Intl.NumberFormat("en-GB");
</script>

<template>
  <div
    class="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border border-border bg-card px-3 py-2.5 sm:px-4"
    data-testid="answer-line"
  >
    <span class="inline-flex items-center gap-2 font-medium">
      <Bot class="size-4 text-muted-foreground" aria-hidden="true" />Answer
    </span>
    <span
      v-if="turn.tokensOut !== null"
      class="text-sm text-muted-foreground tabular-nums"
      data-testid="answer-tokens"
      >{{ fmt.format(turn.tokensOut) }} tokens</span
    >
    <span
      v-if="items.length > 0"
      class="inline-flex items-center gap-2 text-sm tabular-nums"
      :class="provisional ? 'opacity-60' : ''"
      data-testid="answer-usage"
    >
      <span class="flex w-16 gap-0.5" aria-hidden="true">
        <span
          v-for="i in items"
          :key="i.ref"
          :class="[
            'h-1.5 flex-1 rounded-full',
            i.used ? 'bg-success' : 'bg-muted-foreground/30',
          ]"
        />
      </span>
      {{ used }} of {{ items.length }} chunks used
    </span>
    <span class="ml-auto inline-flex items-center gap-2">
      <span
        v-if="turn.model"
        class="hidden text-sm text-muted-foreground sm:inline"
        >{{ turn.model }}</span
      >
      <InfoPopover label="the answer" testid="answer-info">
        <p>
          Message text is never stored. "Used" means the chunk text overlaps the
          answer (3-word sequences<template v-if="turn.usage?.threshold != null"
            >, threshold {{ turn.usage.threshold }}</template
          >). "Not used" is a hint, not proof.
        </p>
        <p v-if="provisional" class="text-warning">
          The assessment is incomplete: the verdicts may change.
        </p>
        <p class="text-muted-foreground tabular-nums">
          <template v-if="turn.tokensIn !== null"
            >{{ fmt.format(turn.tokensIn) }} tokens in.
          </template>
          <template v-if="turn.model">Model {{ turn.model }}. </template>
          Method
          <code class="font-mono text-xs">{{ turn.usage?.method }}</code>.
        </p>
      </InfoPopover>
    </span>
  </div>
</template>
