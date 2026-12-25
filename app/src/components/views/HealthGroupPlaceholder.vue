<script setup lang="ts">
/**
 * A group of the data side before its figures: the real title and labels, a pulse where each value goes. With
 * `room` it is only the unseen space the group keeps in every state, so nothing under it moves.
 */
import { RouterLink } from "vue-router";
import FailedPanel from "@/components/views/FailedPanel.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import Pulse from "@/components/views/Pulse.vue";
import type { PendingRow } from "@/lib/health-data";

defineProps<{
  title: string;
  rows: readonly PendingRow[];
  linesTitle: string | null;
  /** Where a row that links before its value leads. */
  pathOf: (segment: string) => string;
  /** Its rows have a second line. */
  subBelow?: boolean;
  /** The read failed: the title stays, the body says so. */
  failed?: boolean;
  /** This group announces the failure of the read. */
  announce?: boolean;
  room?: { lines: number; link: boolean; note: boolean };
}>();
defineEmits<{ retry: [] }>();
</script>

<template>
  <FailedPanel
    v-if="failed"
    :title="title"
    :announce="announce"
    @retry="$emit('retry')"
  />
  <Panel v-else>
    <template #header><PanelHeader :title="title" /></template>
    <ul>
      <li
        v-for="row in rows"
        :key="row.label"
        class="border-b border-border/60"
        :data-testid="room ? undefined : 'tile-placeholder'"
      >
        <component
          :is="row.segment && !room ? RouterLink : 'div'"
          :to="row.segment && !room ? pathOf(row.segment) : undefined"
          class="flex items-center gap-x-2.5 px-3.5 py-1.5 text-[13px]"
          :class="[
            subBelow && 'flex-wrap',
            row.segment && !room && 'transition-colors hover:bg-accent/30',
          ]"
          :data-testid="room ? undefined : row.testids?.row"
        >
          <span
            class="min-w-0 flex-1 truncate text-muted-foreground"
            :data-testid="room ? undefined : row.testids?.label"
            >{{ row.label }}</span
          >
          <Pulse class="w-14" />
          <span v-if="subBelow" class="w-full text-xs"
            ><Pulse class="w-3/5"
          /></span>
        </component>
      </li>
    </ul>
    <template v-if="linesTitle">
      <PanelHeader :title="linesTitle" class="border-t" />
      <p
        v-for="line in room?.lines ?? 1"
        :key="line"
        class="flex justify-between border-b border-border/60 px-3.5 py-1.5 text-[13px]"
      >
        <Pulse class="w-2/5" />
        <Pulse class="w-14" />
      </p>
      <p v-if="room?.link" class="px-3.5 py-1.5 text-xs">&#8203;</p>
    </template>
    <p v-if="room?.note" class="px-3.5 py-1.5 text-[11px]">
      &#8203;<br />&#8203;
    </p>
  </Panel>
</template>
