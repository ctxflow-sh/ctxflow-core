<script setup lang="ts">
/**
 * "Needs attention" before the answer of Health: five rows laid out as the real ones, one line from `sm` and
 * two under it. `ghost` leaves out the title: an unseen copy only holds the height of the list.
 */
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import Pulse from "@/components/views/Pulse.vue";

defineProps<{ ghost?: boolean }>();
</script>

<template>
  <Panel>
    <template #header>
      <div v-if="ghost" class="h-8 shrink-0" />
      <PanelHeader v-else title="Needs attention" />
    </template>
    <ul>
      <li
        v-for="width in ['w-3/4', 'w-3/5', 'w-2/3', 'w-1/2', 'w-3/5']"
        :key="width"
        class="flex items-center gap-2.5 border-b border-border/60 px-3.5 py-1.5"
      >
        <span class="flex min-w-0 flex-1 flex-col text-[13px] sm:block">
          <Pulse :class="width" />
          <Pulse class="w-2/5 sm:hidden" />
        </span>
        <Pulse class="w-14 text-xs" />
      </li>
    </ul>
  </Panel>
</template>
