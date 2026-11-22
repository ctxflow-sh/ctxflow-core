<script setup lang="ts">
/** Header of a data view: mono eyebrow, title, one line of context and an optional action slot. */
defineProps<{ eyebrow: string; title: string; description?: string }>();
</script>

<template>
  <header class="mb-6 flex flex-wrap items-end justify-between gap-4">
    <div class="min-w-0">
      <p
        class="mb-2 flex items-center gap-2.5 font-mono text-[11px] tracking-[0.18em] text-brand-aqua uppercase before:h-px before:w-4.5 before:bg-brand-aqua before:content-['']"
      >
        {{ eyebrow }}
      </p>
      <h1
        class="text-2xl font-semibold tracking-[-0.02em]"
        data-testid="view-title"
      >
        {{ title }}
      </h1>
      <p
        v-if="description"
        class="mt-1 max-w-2xl text-sm text-muted-foreground"
      >
        {{ description }}
      </p>
    </div>
    <div class="flex items-center gap-2"><slot /></div>
  </header>
</template>
