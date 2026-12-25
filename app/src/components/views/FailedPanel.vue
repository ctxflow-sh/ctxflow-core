<script setup lang="ts">
/**
 * A panel whose read failed: its title stays and the body offers a retry. Another block announces it, unless
 * `announce` says that this one does.
 */
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import ViewError from "@/components/views/ViewError.vue";

defineProps<{ title: string; announce?: boolean }>();
defineEmits<{ retry: [] }>();
</script>

<template>
  <Panel>
    <template #header><PanelHeader :title="title" /></template>
    <ViewError
      compact
      :quiet="!announce"
      what="the health figures"
      @retry="$emit('retry')"
    />
  </Panel>
</template>
