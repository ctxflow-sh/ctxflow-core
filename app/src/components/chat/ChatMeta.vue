<script setup lang="ts">
/** Who a conversation is with, how long it is and what it cost, above the chat. */
import { RouterLink } from "vue-router";
import CostAmount from "@/components/views/CostAmount.vue";
import type { AnalyticsCost } from "@/generated/api/types.gen";
import type { ChatAbout } from "@/lib/chat-links";

defineProps<{
  about: ChatAbout[];
  /** Of the whole conversation; without an amount nothing is said. */
  cost?: AnalyticsCost | null;
}>();
</script>

<template>
  <ul
    class="flex min-w-0 flex-wrap items-center gap-x-2 text-xs text-muted-foreground"
    aria-label="About this conversation"
    data-testid="chat-meta"
  >
    <li v-for="(p, i) in about" :key="p.id" class="min-w-0">
      <span v-if="i > 0" class="mr-2" aria-hidden="true">·</span>
      <RouterLink
        v-if="p.to"
        :to="p.to"
        :aria-label="p.name"
        class="rounded-sm break-all underline underline-offset-2 outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50 max-md:inline-block max-md:py-1.5"
        :data-testid="`chat-meta-${p.id}`"
        >{{ p.text }}</RouterLink
      >
      <span v-else class="break-all">{{ p.text }}</span>
    </li>
    <li v-if="cost && cost.amount !== null">
      <span class="mr-2" aria-hidden="true">·</span>
      <span class="tabular-nums" data-testid="chat-conversation-cost"
        >Cost <CostAmount :cost="cost"
      /></span>
    </li>
  </ul>
</template>
