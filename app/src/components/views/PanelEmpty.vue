<script setup lang="ts">
/** The empty state of a panel: a dashed box with a line of text (or a few lines and links), inside the panel's own padding. */
import type { HTMLAttributes } from "vue";
import { cn } from "@/lib/utils";

const props = defineProps<{ class?: HTMLAttributes["class"] }>();
</script>

<template>
  <div
    :class="
      cn(
        'm-3 rounded-lg border border-dashed border-border p-6 text-sm text-muted-foreground',
        props.class,
      )
    "
  >
    <slot />
  </div>
</template>
