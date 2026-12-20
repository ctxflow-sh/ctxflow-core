<script setup lang="ts">
/**
 * An edge-to-edge section of a workspace: no radius, no shadow, the page background. The borders come
 * from the parent grid or from the `border` prop. `scroll` makes the body fill the free height and
 * scroll on its own (from `lg`, where the workspace is bounded; below it the page scrolls).
 */
import { cn } from "@/lib/utils";

defineProps<{
  /** Sides that draw a border. */
  border?: ReadonlyArray<"t" | "r" | "b" | "l">;
  /** The body scrolls inside the panel instead of the page. */
  scroll?: boolean;
}>();
</script>

<template>
  <section
    :class="
      cn(
        'flex min-w-0 flex-col bg-background',
        border?.includes('t') && 'border-t border-border',
        border?.includes('r') && 'border-r border-border',
        border?.includes('b') && 'border-b border-border',
        border?.includes('l') && 'border-l border-border',
        scroll && 'lg:min-h-0 lg:flex-1',
      )
    "
  >
    <slot name="header" />
    <div :class="scroll ? 'lg:min-h-0 lg:flex-1 lg:overflow-auto' : ''">
      <slot />
    </div>
  </section>
</template>
