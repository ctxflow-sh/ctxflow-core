<script setup lang="ts">
/**
 * An (i) button that opens the "why" and "how to fix" of an item. The explanation
 * and the guide link live here, never inline. `unlockedBy` gets its index-writes and source-reads mentions linked.
 */
import { BookOpen, Info } from "@lucide/vue";
import DocLinkedText from "@/components/views/DocLinkedText.vue";
import { plainCodes } from "@/lib/signals";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";

defineOptions({ inheritAttrs: false });

defineProps<{
  /** Accessible name of the button. */
  label: string;
  /** What the item is, or why it has this state. */
  text?: string | null;
  /** What unlocks it. */
  unlockedBy?: string | null;
  docsPath?: string | null;
  /** Signal id or reason code used for the guide link when the text names none. */
  code?: string | null;
  testid?: string;
}>();
</script>

<template>
  <Popover>
    <PopoverTrigger
      v-bind="$attrs"
      class="inline-flex size-5 shrink-0 items-center justify-center rounded-full text-muted-foreground outline-none hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50"
      :aria-label="`About ${label}`"
      :data-testid="testid ?? 'info'"
    >
      <Info class="size-3.5" aria-hidden="true" />
    </PopoverTrigger>
    <PopoverContent
      class="flex flex-col gap-2 text-[13px]"
      align="start"
      :collision-padding="8"
    >
      <slot />
      <p v-if="text" data-testid="info-text">{{ plainCodes(text) }}</p>
      <p v-if="unlockedBy" data-testid="figure-unlocked-by">
        <span class="text-muted-foreground">Unlocked by </span
        ><DocLinkedText :text="unlockedBy" :code="code" />
      </p>
      <NuxtLink
        v-if="docsPath"
        :to="docsPath"
        target="_blank"
        class="inline-flex items-center gap-1 text-primary underline underline-offset-2"
        data-testid="doc-link"
        ><BookOpen class="size-3.5" aria-hidden="true" />guide</NuxtLink
      >
    </PopoverContent>
  </Popover>
</template>
