<script setup lang="ts">
/**
 * The empty state of a panel: a dashed box inside the panel's own padding. `plain` holds a line of
 * text (or a few lines and links); `centered` holds a centred icon and title on a faint fill.
 */
import type { HTMLAttributes } from "vue";
import { cn } from "@/lib/utils";

const props = defineProps<{
  variant?: "plain" | "centered";
  class?: HTMLAttributes["class"];
}>();
</script>

<template>
  <div
    :class="
      cn(
        'm-3 rounded-lg border border-dashed border-border',
        props.variant === 'centered'
          ? 'bg-muted/20 p-8 text-center'
          : 'p-6 text-sm text-muted-foreground',
        props.class,
      )
    "
  >
    <slot />
  </div>
</template>
