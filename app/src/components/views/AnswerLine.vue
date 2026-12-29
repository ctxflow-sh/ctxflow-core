<script setup lang="ts">
/**
 * The answer in one line: tokens out; the tokens in and the model live in the (i), the model
 * shows in the line only when it is known. A turn with model calls also has its cost, and the prompts they used.
 * The text is in the block under the turn header.
 */

import { Bot } from "@lucide/vue";
import InfoPopover from "@/components/views/InfoPopover.vue";
import TurnCost from "@/components/views/TurnCost.vue";
import TurnPrompts from "@/components/views/TurnPrompts.vue";
import type { AnalyticsTurnDetailBody as TurnDetail } from "@/generated/api/types.gen";
import { formatCount } from "@/lib/format";

defineProps<{ turn: TurnDetail }>();
</script>

<template>
  <div class="border-y border-border" data-testid="answer">
    <div
      class="flex flex-wrap items-center gap-x-4 gap-y-2 px-3.5 py-2"
      data-testid="answer-line"
    >
      <span class="inline-flex items-center gap-2 font-medium">
        <Bot class="size-4 text-muted-foreground" aria-hidden="true" />Answer
      </span>
      <span
        v-if="turn.tokensOut !== null"
        class="text-sm text-muted-foreground tabular-nums"
        data-testid="answer-tokens"
        >{{ formatCount(turn.tokensOut) }} tokens</span
      >
      <TurnCost v-if="turn.cost" :key="turn.ref" :cost="turn.cost" />
      <TurnPrompts v-if="turn.prompts.length > 0" :prompts="turn.prompts" />
      <span class="ml-auto inline-flex items-center gap-2">
        <span
          v-if="turn.model"
          class="hidden text-sm text-muted-foreground sm:inline"
          >{{ turn.model }}</span
        >
        <InfoPopover label="the answer" testid="answer-info">
          <p class="text-muted-foreground tabular-nums">
            <template v-if="turn.tokensIn !== null"
              >{{ formatCount(turn.tokensIn) }} tokens in.
            </template>
            <template v-if="turn.model">Model {{ turn.model }}. </template>
          </p>
        </InfoPopover>
      </span>
    </div>
  </div>
</template>
