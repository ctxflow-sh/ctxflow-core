<script setup lang="ts" generic="T extends string">
/** One choice of a few, as a row of pressed buttons. Each carries `data-testid="<testid>-<id>"`. */
defineProps<{
  options: ReadonlyArray<{ id: T; label: string }>;
  /** What is chosen, for assistive technology ("Tokens by"). */
  label: string;
  testid: string;
  disabled?: boolean;
}>();
const chosen = defineModel<T>({ required: true });
</script>

<template>
  <div
    class="inline-flex overflow-hidden rounded-md border border-border"
    role="group"
    :aria-label="label"
  >
    <button
      v-for="o in options"
      :key="o.id"
      type="button"
      class="px-2.5 py-1 text-xs outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:ring-inset disabled:opacity-55"
      :class="
        chosen === o.id
          ? 'bg-accent text-accent-foreground'
          : 'text-muted-foreground'
      "
      :disabled="disabled"
      :aria-pressed="chosen === o.id"
      :data-testid="`${testid}-${o.id}`"
      @click="chosen = o.id"
    >
      {{ o.label }}
    </button>
  </div>
</template>
