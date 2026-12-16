<script setup lang="ts">
/**
 * A {@link Panel} with its title row (actions on the right) and a one-line description under it.
 * Used by the sections of the credentials page, which sit in a grid that draws their lines.
 */
import PageNote from "@/components/app/PageNote.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";

defineProps<{
  title: string;
  /** Sides that draw a border, as in `Panel`. */
  border?: ReadonlyArray<"t" | "r" | "b" | "l">;
}>();
</script>

<template>
  <Panel :border="border">
    <template #header>
      <PanelHeader :title="title"><slot name="actions" /></PanelHeader>
      <PageNote v-if="$slots.description" size="xs">
        <slot name="description" />
      </PageNote>
    </template>
    <slot />
  </Panel>
</template>
