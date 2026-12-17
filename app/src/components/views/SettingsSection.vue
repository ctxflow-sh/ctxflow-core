<script setup lang="ts">
/** A titled group of {@link SettingsRow}s: a 32 px header like a panel's, then the rows. */
import PanelHeader from "@/components/views/PanelHeader.vue";

defineProps<{ title: string; count?: number | string }>();
</script>

<template>
  <section class="flex flex-col" :aria-label="title">
    <PanelHeader :title="title" :count="count"
      ><slot name="actions"
    /></PanelHeader>
    <slot />
  </section>
</template>
