<script setup lang="ts">
/**
 * A {@link Panel} with its title row (actions on the right) and a one-line description under it.
 * Used by the sections of the credentials page, which sit in a grid that draws their lines.
 */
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
      <p
        v-if="$slots.description"
        class="border-b border-border px-3.5 py-2 text-xs text-muted-foreground"
      >
        <slot name="description" />
      </p>
    </template>
    <slot />
  </Panel>
</template>
