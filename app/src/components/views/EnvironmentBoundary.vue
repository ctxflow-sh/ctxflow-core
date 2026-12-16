<script setup lang="ts">
/** The loading and failure states of the environment of a view: its content shows once the environment and its signals are loaded; an unknown environment reads "not found". */
import QueryState from "@/components/app/QueryState.vue";
import type { EnvironmentView } from "@/composables/useEnvironmentView";

defineProps<{ env: EnvironmentView }>();
</script>

<template>
  <QueryState
    page
    :pending="env.pending.value"
    :error="env.error.value"
    @retry="env.reload()"
  >
    <slot />
  </QueryState>
</template>
