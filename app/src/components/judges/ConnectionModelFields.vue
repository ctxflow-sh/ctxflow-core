<script setup lang="ts">
/**
 * The two fields that name a model: the connection and, once one is chosen, the model. They take two cells of the grid
 * of the caller, who decides what a change of connection does to the model.
 */
import { computed } from "vue";
import ModelField from "@/components/judges/ModelField.vue";
import SelectField from "@/components/views/SelectField.vue";
import { MODEL_PROVIDER_LABELS } from "@/lib/model-connections";
import type { LlmconnectionsConnectionBody as Connection } from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  /** The connections that can be chosen. */
  connections: readonly Connection[];
  connectionId: string;
  /** `data-testid` of the connection select. */
  testid: string;
  /** The option for no connection; absent when one is always chosen. */
  placeholder?: string;
}>();
const emit = defineEmits<{ choose: [connectionId: string] }>();
const model = defineModel<string>({ required: true });

const connection = computed(
  () => props.connections.find((c) => c.id === props.connectionId) ?? null,
);
const options = computed(() => [
  ...(props.placeholder === undefined
    ? []
    : [{ value: "", label: props.placeholder }]),
  ...props.connections.map((c) => ({
    value: c.id,
    label: `${c.name} (${MODEL_PROVIDER_LABELS[c.provider]})`,
  })),
]);
</script>

<template>
  <div class="contents">
    <SelectField
      :model-value="connectionId"
      :options="options"
      label="Model connection"
      :testid="testid"
      stacked
      @update:model-value="emit('choose', $event ?? '')"
    />
    <ModelField
      v-if="connection !== null"
      :key="connection.id"
      v-model="model"
      :project-id="projectId"
      :connection-id="connection.id"
      :base-url="connection.baseUrl"
      :key-last4="connection.keyLast4"
    />
  </div>
</template>
