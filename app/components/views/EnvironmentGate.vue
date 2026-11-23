<script setup lang="ts">
/** Shows the empty-project or waiting state instead of the view while the environment has no data. */
import type { EnvironmentCapabilities } from "#shared/capabilities";
import EmptyProject from "@/components/views/EmptyProject.vue";
import WaitingForData from "@/components/views/WaitingForData.vue";

defineProps<{
  /** `empty`: no key traffic; `waiting`: key created, no span yet; anything else renders the view. */
  state: string;
  caps: EnvironmentCapabilities;
  keysHref: string;
}>();
defineEmits<{ check: [] }>();
</script>

<template>
  <EmptyProject v-if="state === 'empty'" :keys-href="keysHref" />
  <WaitingForData
    v-else-if="state === 'waiting'"
    :caps="caps"
    @check="$emit('check')"
  />
  <slot v-else />
</template>
