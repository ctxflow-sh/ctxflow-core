<script setup lang="ts">
/** Mockup-only frame of one scenario of a page: a badge, what the API returned, then the view. */
import { Badge } from "@/components/ui/badge";

defineProps<{
  id: string;
  title: string;
  /** One line: which response this scenario stands for. */
  note: string;
}>();
</script>

<template>
  <section :id="id" class="mt-10 scroll-mt-6" :data-testid="`scenario-${id}`">
    <div class="mb-3 flex flex-wrap items-baseline gap-x-3 gap-y-1">
      <Badge variant="soft">{{ title }}</Badge>
      <span class="text-xs text-muted-foreground">{{ note }}</span>
    </div>
    <div class="rounded-lg border border-primary/30 p-4">
      <slot />
    </div>
  </section>
</template>
