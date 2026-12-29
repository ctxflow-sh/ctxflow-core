<script setup lang="ts">
/** Adds a judge for a number or like field, with its first prompt. */
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import PromptEditor from "@/components/app/PromptEditor.vue";
import SelectField from "@/components/views/SelectField.vue";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useDialogSubmit } from "@/composables/useDialogSubmit";
import { errorMessage } from "@/lib/errors";
import { VALUE_TYPE_LABELS } from "@/lib/scores";
import {
  createEvaluatorMutation,
  listEvaluatorsQueryKey,
  listScoreConfigsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";

const props = defineProps<{ projectId: string }>();
const emit = defineEmits<{ saved: [message: string] }>();
const open = defineModel<boolean>("open", { required: true });

const name = ref("");
const fieldId = ref("");
const instructions = ref("");

const queryClient = useQueryClient();
const fields = useQuery(
  computed(() => ({
    ...listScoreConfigsOptions({ path: { projectId: props.projectId } }),
    enabled: open.value,
  })),
);
const options = computed(() =>
  (fields.data.value ?? [])
    .filter(
      (f) =>
        f.archivedAt === null &&
        f.valueType !== "text" &&
        f.appliesTo === "answer",
    )
    .map((f) => ({
      value: f.id,
      label: `${f.name} (${VALUE_TYPE_LABELS[f.valueType]})`,
    })),
);
watch(
  [options, open],
  () => {
    if (open.value && !options.value.some((o) => o.value === fieldId.value))
      fieldId.value = options.value[0]?.value ?? "";
  },
  { immediate: true },
);

const create = useMutation(createEvaluatorMutation());
const incomplete = computed(
  () =>
    name.value.trim() === "" ||
    fieldId.value === "" ||
    instructions.value.trim() === "",
);
const { error, submit } = useDialogSubmit({
  open,
  blocked: () => create.isPending.value || incomplete.value,
  save: async () => {
    const added = await create.mutateAsync({
      path: { projectId: props.projectId },
      body: {
        name: name.value,
        fieldId: fieldId.value,
        instructions: instructions.value,
      },
    });
    await queryClient.invalidateQueries({
      queryKey: listEvaluatorsQueryKey({
        path: { projectId: props.projectId },
      }),
    });
    return `Judge "${added.name}" added.`;
  },
  saved: (message) => emit("saved", message),
  fallback: "Could not add the judge.",
  explain: (e, fallback) =>
    errorMessage(e, fallback).replaceAll("Instructions: ", "Prompt: "),
});

watch(open, (isOpen) => {
  if (!isOpen) return;
  name.value = "";
  instructions.value = "";
  error.value = "";
});
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent
      class="max-h-[90dvh] overflow-y-auto sm:max-w-3xl"
      data-testid="judge-dialog"
    >
      <form class="flex min-w-0 flex-col gap-4" @submit.prevent="submit">
        <DialogHeader>
          <DialogTitle>Add a judge</DialogTitle>
          <DialogDescription>
            A judge fills one field. It can be a number from 0 to 1 or like and
            dislike.
          </DialogDescription>
        </DialogHeader>
        <div class="grid min-w-0 gap-3 sm:grid-cols-2">
          <div class="min-w-0 space-y-1">
            <Label for="judge-name">Name</Label>
            <Input
              id="judge-name"
              v-model="name"
              maxlength="80"
              autocomplete="off"
              data-testid="judge-name"
            />
          </div>
          <SelectField
            v-model="fieldId"
            :options="options"
            label="Fills the field"
            testid="judge-field"
            stacked
          />
        </div>
        <PromptEditor
          v-model="instructions"
          :disabled="create.isPending.value"
          :invalid="error !== ''"
        />
        <p
          v-if="error"
          role="alert"
          class="text-sm text-destructive"
          data-testid="judge-error"
        >
          {{ error }}
        </p>
        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            data-testid="judge-cancel"
            @click="open = false"
            >Cancel</Button
          >
          <Button
            type="submit"
            :disabled="create.isPending.value || incomplete"
            data-testid="judge-save"
            >Add judge</Button
          >
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>
