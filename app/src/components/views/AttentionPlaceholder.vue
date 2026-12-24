<script setup lang="ts">
/** "Needs attention" before the answer of Health. */
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import Pulse from "@/components/views/Pulse.vue";
</script>

<template>
  <Panel>
    <template #header><PanelHeader title="Needs attention" /></template>
    <ul>
      <li
        v-for="width in ['w-3/4', 'w-3/5', 'w-2/3', 'w-1/2', 'w-3/5']"
        :key="width"
        class="flex items-center gap-2.5 border-b border-border/60 px-3.5 py-1.5 text-[13px]"
      >
        <span class="min-w-0 flex-1"><Pulse :class="width" /></span>
        <Pulse class="w-14" />
      </li>
    </ul>
  </Panel>
</template>
