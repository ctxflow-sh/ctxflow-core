<script setup lang="ts">
/** A group of the data side before its figures: the real title and labels, a pulse where each value goes. */
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import Pulse from "@/components/views/Pulse.vue";
import ViewError from "@/components/views/ViewError.vue";

defineProps<{
  title: string;
  labels: readonly string[];
  linesTitle: string | null;
  /** Its rows have a second line. */
  subBelow?: boolean;
  /** The read failed: the title stays, the body says so. */
  failed?: boolean;
}>();
defineEmits<{ retry: [] }>();
</script>

<template>
  <Panel>
    <template #header><PanelHeader :title="title" /></template>
    <ViewError
      v-if="failed"
      compact
      quiet
      what="the health figures"
      @retry="$emit('retry')"
    />
    <template v-else>
      <ul>
        <li
          v-for="label in labels"
          :key="label"
          class="flex items-center gap-x-2.5 border-b border-border/60 px-3.5 py-1.5 text-[13px]"
          :class="subBelow && 'flex-wrap'"
          data-testid="tile-placeholder"
        >
          <span class="min-w-0 flex-1 truncate text-muted-foreground">{{
            label
          }}</span>
          <Pulse class="w-14" />
          <span v-if="subBelow" class="w-full text-xs"
            ><Pulse class="w-3/5"
          /></span>
        </li>
      </ul>
      <template v-if="linesTitle">
        <PanelHeader :title="linesTitle" class="border-t" />
        <p
          class="flex justify-between border-b border-border/60 px-3.5 py-1.5 text-[13px]"
        >
          <Pulse class="w-2/5" />
          <Pulse class="w-14" />
        </p>
      </template>
    </template>
  </Panel>
</template>
