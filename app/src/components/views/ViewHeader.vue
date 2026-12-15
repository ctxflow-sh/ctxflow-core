<script setup lang="ts">
/** Header of a data view: a 1-2 word title, an optional (i) with what the view is, and an action slot. */
import InfoPopover from "@/components/views/InfoPopover.vue";

defineProps<{ title: string; info?: string }>();
</script>

<template>
  <header class="mb-6 flex flex-wrap items-center justify-between gap-4">
    <h1
      class="flex items-center gap-2 text-2xl font-semibold tracking-[-0.02em]"
      data-testid="view-title"
    >
      {{ title }}
      <InfoPopover
        v-if="info"
        :label="title"
        :text="info"
        testid="view-title-info"
      />
    </h1>
    <div class="flex items-center gap-2"><slot /></div>
  </header>
</template>
