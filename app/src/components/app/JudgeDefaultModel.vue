<script setup lang="ts">
/**
 * The default model of one judge: the connection and the model that a run is offered. Without the permission it only
 * reads.
 */
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed, onUnmounted, ref, watch } from "vue";
import ConnectionModelFields from "@/components/judges/ConnectionModelFields.vue";
import { Button } from "@/components/ui/button";
import { useEvaluatorRights } from "@/composables/useEvaluatorRights";
import { errorMessage } from "@/lib/errors";
import { defaultModelOf } from "@/lib/judges";
import {
  listEvaluatorsQueryKey,
  listLlmConnectionsOptions,
  setEvaluatorDefaultModelMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { EvalsEvaluatorBody as Judge } from "@/generated/api/types.gen";

const props = defineProps<{ projectId: string; judge: Judge }>();
const emit = defineEmits<{ dirty: [value: boolean] }>();

const { canConfigure } = useEvaluatorRights();
const queryClient = useQueryClient();
const connections = useQuery(
  listLlmConnectionsOptions({ path: { projectId: props.projectId } }),
);
const usable = computed(() =>
  (connections.data.value ?? []).filter((c) => c.keyState !== "needs_new_key"),
);
const saved = computed(() => {
  const list = connections.data.value;
  return list === undefined
    ? { use: null, note: "" }
    : defaultModelOf(props.judge, list);
});

const connectionId = ref("");
const model = ref("");
const notice = ref("");
const failure = ref("");
const connection = computed(
  () => usable.value.find((c) => c.id === connectionId.value) ?? null,
);
/** A new saved default shows, unless it would replace a choice that was not saved. */
watch(
  [
    () => saved.value.use?.connectionId ?? "",
    () => saved.value.use?.model ?? "",
  ],
  ([id, name], [oldId, oldName]) => {
    if (connectionId.value !== (oldId ?? "")) return;
    if (model.value.trim() !== (oldName ?? "")) return;
    connectionId.value = id;
    model.value = name;
  },
  { immediate: true },
);
/** A name of one provider means nothing to another one. */
function choose(id: string): void {
  connectionId.value = id;
  model.value = "";
}

const changed = computed(
  () =>
    connectionId.value !== (saved.value.use?.connectionId ?? "") ||
    model.value.trim() !== (saved.value.use?.model ?? ""),
);
watch(
  () => canConfigure.value && changed.value,
  (dirty) => emit("dirty", dirty),
  { immediate: true },
);
onUnmounted(() => emit("dirty", false));
watch([connectionId, model], () => (failure.value = ""));

/** What a person who cannot change it reads. */
const summary = computed(() => {
  const use = saved.value.use;
  if (use === null) return "No default model.";
  const name = usable.value.find((c) => c.id === use.connectionId)?.name ?? "";
  return `${use.model}, with the connection "${name}".`;
});

const update = useMutation(setEvaluatorDefaultModelMutation());

/** Saves a default; two empty texts remove it. */
async function save(id: string, name: string): Promise<void> {
  notice.value = "";
  failure.value = "";
  try {
    await update.mutateAsync({
      path: { projectId: props.projectId, evaluatorId: props.judge.id },
      body: { connectionId: id, model: name },
    });
    if (id === "") choose("");
    await queryClient.invalidateQueries({
      queryKey: listEvaluatorsQueryKey({
        path: { projectId: props.projectId },
      }),
    });
    notice.value =
      id === "" ? "Default model removed." : "Default model saved.";
  } catch (e) {
    failure.value = errorMessage(e, "Could not save the default model.");
  }
}
</script>

<template>
  <fieldset
    class="flex min-w-0 flex-col gap-2 rounded-md border border-border p-3"
    data-testid="judge-default-model"
  >
    <legend class="px-1 text-sm font-semibold">Default model</legend>
    <p
      v-if="saved.note"
      class="text-sm [overflow-wrap:anywhere]"
      data-testid="judge-default-unused"
    >
      {{ saved.note }}
    </p>
    <p
      v-if="!canConfigure"
      class="text-sm [overflow-wrap:anywhere]"
      data-testid="judge-default-summary"
    >
      {{ summary }}
    </p>
    <template v-else>
      <p
        v-if="connections.data.value !== undefined && usable.length === 0"
        class="text-sm text-muted-foreground"
      >
        Add a model connection that works to set a default model.
      </p>
      <div v-else class="grid min-w-0 gap-3 sm:grid-cols-2">
        <ConnectionModelFields
          v-model="model"
          :project-id="projectId"
          :connections="usable"
          :connection-id="connectionId"
          placeholder="Choose a connection"
          testid="judge-default-connection"
          @choose="choose"
        />
      </div>
      <p v-if="failure" role="alert" class="text-sm text-destructive">
        {{ failure }}
      </p>
      <p role="status" class="text-sm text-success empty:hidden">
        {{ notice }}
      </p>
      <div class="flex flex-wrap gap-2">
        <Button
          type="button"
          size="sm"
          :disabled="
            update.isPending.value ||
            !changed ||
            connection === null ||
            model.trim() === ''
          "
          data-testid="judge-default-save"
          @click="save(connectionId, model.trim())"
          >Save the default model</Button
        >
        <Button
          v-if="judge.defaultModel !== null"
          type="button"
          variant="outline"
          size="sm"
          :disabled="update.isPending.value"
          data-testid="judge-default-remove"
          @click="save('', '')"
          >Remove the default</Button
        >
      </div>
    </template>
  </fieldset>
</template>
