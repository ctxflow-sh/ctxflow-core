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
  <!-- In a cell taller than the message, the body takes the height and centres it, as a chart does. -->
  <Panel class="[&>div]:flex [&>div]:flex-1 [&>div]:flex-col">
    <template #header><PanelHeader :title="title" /></template>
    <ViewError
      compact
      class="flex-1"
      :quiet="!announce"
      what="the health figures"
      @retry="$emit('retry')"
    />
  </Panel>
</template>
