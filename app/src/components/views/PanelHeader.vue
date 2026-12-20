<script setup lang="ts">
/** Title row of a {@link Panel}: 32 px, small uppercase label, optional count and an actions slot. */
defineProps<{
  title: string;
  /** Number shown after the title, e.g. the rows of the panel. */
  count?: number | string;
  /** `destructive` colours the label and the top border (a danger zone); the bottom border stays neutral. */
  tone?: "default" | "destructive";
}>();
</script>

<template>
  <header
    :class="[
      'flex h-8 shrink-0 items-center gap-2 border-b border-border bg-sidebar px-3.5 text-[11px] tracking-[0.08em] uppercase',
      tone === 'destructive'
        ? 'border-t border-t-destructive/40 text-destructive'
        : 'text-muted-foreground',
    ]"
  >
    <h2 class="truncate font-medium">{{ title }}</h2>
    <span v-if="count !== undefined" class="tabular-nums">{{ count }}</span>
    <div class="ml-auto flex items-center gap-2 normal-case tracking-normal">
      <slot />
    </div>
  </header>
</template>
