<script setup lang="ts">
/**
 * The ingest state as one glyph in the fixed palette: filled green dot (receiving), hollow amber
 * ring (silent), red cross (rejected), pulsing grey dot (waiting), hollow grey ring (no key).
 */
import { X } from "@lucide/vue";
import type { IngestState } from "@/design/ux-p3";

defineProps<{ state: IngestState }>();
</script>

<template>
  <span
    class="relative inline-flex size-2.5 shrink-0 items-center justify-center"
    :data-state="state"
    aria-hidden="true"
  >
    <X
      v-if="state === 'rejected'"
      class="size-3 text-destructive"
      :stroke-width="3"
    />
    <template v-else-if="state === 'waiting'">
      <span
        class="absolute inline-flex size-full animate-ping rounded-full bg-muted-foreground/60 motion-reduce:animate-none"
      />
      <span class="relative size-2 rounded-full bg-muted-foreground" />
    </template>
    <span
      v-else
      :class="[
        'size-2 rounded-full',
        state === 'receiving' &&
          'bg-success shadow-[0_0_6px] shadow-success/60',
        state === 'silent' && 'border-2 border-warning',
        state === 'no_key' && 'border-2 border-muted-foreground/70',
      ]"
    />
  </span>
</template>
