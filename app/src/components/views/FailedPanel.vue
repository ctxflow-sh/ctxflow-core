<script setup lang="ts">
/** A panel whose read failed: its title stays and the body offers a retry. Another block announces it. */
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import ViewError from "@/components/views/ViewError.vue";

defineProps<{ title: string }>();
defineEmits<{ retry: [] }>();
</script>

<template>
  <Panel>
    <template #header><PanelHeader :title="title" /></template>
    <ViewError
      compact
      quiet
      what="the health figures"
      @retry="$emit('retry')"
    />
  </Panel>
</template>
