<script setup lang="ts">
/** Who a conversation is with and how long it is, above the chat. */
import { RouterLink } from "vue-router";
import type { ChatAbout } from "@/lib/chat-links";

defineProps<{ about: ChatAbout[] }>();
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
  </ul>
</template>
