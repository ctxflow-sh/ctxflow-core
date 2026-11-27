<script setup lang="ts">
/** Mockup-only block at the top of a design page: the contract additions it proposes, folded. */
import { ChevronRight, NotebookPen } from "@lucide/vue";

defineProps<{ title?: string }>();
</script>

<template>
  <details
    class="group mb-6 rounded-lg border border-dashed border-primary/40 bg-accent/30"
    data-testid="design-notes"
  >
    <summary
      class="flex cursor-pointer list-none items-center gap-2 px-4 py-2 font-mono text-[11px] tracking-[0.16em] text-muted-foreground uppercase [&::-webkit-details-marker]:hidden"
    >
      <ChevronRight
        class="size-3.5 transition-transform group-open:rotate-90"
        aria-hidden="true"
      />
      <NotebookPen class="size-3.5" aria-hidden="true" />
      {{ title ?? "Design notes" }}
    </summary>
    <div
      class="flex max-w-4xl flex-col gap-1.5 px-4 pt-1 pb-4 text-[13px] leading-relaxed [&_code]:rounded [&_code]:bg-muted [&_code]:px-1 [&_code]:font-mono [&_code]:text-[12px] [&_h3]:mt-2 [&_h3]:text-sm [&_h3]:font-medium [&_li]:ml-4 [&_li]:list-disc [&_pre]:overflow-x-auto [&_pre]:rounded-md [&_pre]:border [&_pre]:border-border [&_pre]:bg-card [&_pre]:p-3 [&_pre]:font-mono [&_pre]:text-[12px]"
    >
      <slot />
    </div>
  </details>
</template>
