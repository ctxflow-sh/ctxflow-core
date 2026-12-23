<script setup lang="ts">
/** The pages that show what the side panel is about. In a queue they open in a new tab: the place is kept. */
import { ArrowRight, ExternalLink } from "@lucide/vue";
import { RouterLink } from "vue-router";
import type { ChatLink } from "@/lib/chat-links";

defineProps<{
  links: ChatLink[];
  newTab: boolean;
  /** The trace is left out because it shows the scores of others. */
  blind: boolean;
}>();
</script>

<template>
  <nav v-if="links.length > 0" aria-label="Related pages">
    <ul class="flex flex-col items-start">
      <li v-for="l in links" :key="l.id" class="max-w-full">
        <RouterLink
          :to="l.to"
          :target="newTab ? '_blank' : undefined"
          class="inline-flex min-h-7 items-center gap-1.5 rounded-sm text-[13px] text-primary underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50 max-md:min-h-9"
          :data-testid="`chat-link-${l.id}`"
        >
          {{ l.label }}
          <component
            :is="newTab ? ExternalLink : ArrowRight"
            class="size-3.5 shrink-0"
            aria-hidden="true"
          />
          <span v-if="newTab" class="sr-only">(opens in a new tab)</span>
        </RouterLink>
      </li>
    </ul>
    <p v-if="blind" class="text-xs text-muted-foreground">
      The trace shows the scores of others: it is linked once you finish.
    </p>
  </nav>
</template>
