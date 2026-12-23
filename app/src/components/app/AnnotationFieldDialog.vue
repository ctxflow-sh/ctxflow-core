<script setup lang="ts">
/** Form of an annotation field: all of it to add one, only the description to edit one. */
import { useMutation } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import ChipGroup from "@/components/views/ChipGroup.vue";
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
import {
  createScoreConfigMutation,
  updateScoreConfigMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { EvalsFieldBody as Field } from "@/generated/api/types.gen";
import { useDialogSubmit } from "@/composables/useDialogSubmit";
import {
  APPLIES_TO,
  APPLIES_TO_LABELS,
  VALUE_TYPES,
  VALUE_TYPE_LABELS,
  VALUE_TYPE_USES,
  fieldErrorMessage,
  type ScoreValueType,
} from "@/lib/scores";

const props = defineProps<{
  projectId: string;
  /** The field whose description is edited; null to add one. */
  field: Field | null;
}>();
const emit = defineEmits<{ saved: [message: string] }>();
const open = defineModel<boolean>("open", { required: true });

const valueType = ref<ScoreValueType>("like");
const appliesTo = ref<Field["appliesTo"]>("answer");
const name = ref("");
const description = ref("");

const create = useMutation(createScoreConfigMutation());
const update = useMutation(updateScoreConfigMutation());
const saving = computed(() => create.isPending.value || update.isPending.value);

const incomplete = computed(
  () => props.field === null && name.value.trim() === "",
);

async function save(): Promise<string> {
  const target = props.field;
  if (target !== null) {
    await update.mutateAsync({
      path: { projectId: props.projectId, configId: target.id },
      body: { description: description.value },
    });
    return `Description of "${target.name}" saved.`;
  }
  const added = await create.mutateAsync({
    path: { projectId: props.projectId },
    body: {
      name: name.value,
      valueType: valueType.value,
      appliesTo: appliesTo.value,
      description: description.value,
      annotatable: true,
    },
  });
  return `"${added.name}" added.`;
}

const { error, submit } = useDialogSubmit({
  open,
  blocked: () => saving.value || incomplete.value,
  save,
  saved: (message) => emit("saved", message),
  fallback: "Could not save the field.",
  explain: fieldErrorMessage,
});

watch(open, (isOpen) => {
  if (!isOpen) return;
  name.value = "";
  description.value = props.field?.description ?? "";
  valueType.value = "like";
  appliesTo.value = "answer";
  error.value = "";
});
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent class="max-h-[90vh] overflow-y-auto">
      <form class="flex flex-col gap-4" @submit.prevent="submit">
        <DialogHeader>
          <DialogTitle>{{
            field === null
              ? "Add a field"
              : `Edit the description of "${field.name}"`
          }}</DialogTitle>
          <DialogDescription>
            The description is shown to the people who annotate.
          </DialogDescription>
        </DialogHeader>
        <div v-if="field === null" class="flex flex-col gap-1.75">
          <Label for="score-field-name">Name</Label>
          <Input
            id="score-field-name"
            v-model="name"
            maxlength="80"
            autocomplete="off"
            placeholder="completeness"
            data-testid="score-field-name"
            :disabled="saving"
          />
        </div>
        <div class="flex flex-col gap-1.75">
          <Label for="score-field-description">Description</Label>
          <Input
            id="score-field-description"
            v-model="description"
            maxlength="500"
            autocomplete="off"
            placeholder="Does it answer the whole question?"
            data-testid="score-field-description"
            :disabled="saving"
          />
        </div>
        <div v-if="field === null" class="flex flex-col gap-1.75">
          <span class="text-sm font-medium">Applies to</span>
          <ChipGroup
            :options="
              APPLIES_TO.map((a) => ({ id: a, label: APPLIES_TO_LABELS[a] }))
            "
            :current="appliesTo"
            label="Applies to"
            testid="score-field-applies"
            item-testid="score-field-applies-"
            @select="
              (id) => (appliesTo = APPLIES_TO.find((a) => a === id) ?? 'answer')
            "
          />
          <p class="text-[13px] text-muted-foreground">
            Answer: filled for each answer. Conversation: filled once for the
            whole conversation. This cannot change later.
          </p>
        </div>
        <div v-if="field === null" class="flex flex-col gap-1.75">
          <span class="text-sm font-medium">How it is filled</span>
          <ChipGroup
            wrap
            :options="
              VALUE_TYPES.map((t) => ({ id: t, label: VALUE_TYPE_LABELS[t] }))
            "
            :current="valueType"
            label="How it is filled"
            testid="score-field-types"
            item-testid="score-field-type-"
            @select="
              (id) => (valueType = VALUE_TYPES.find((t) => t === id) ?? 'like')
            "
          />
          <div class="text-[13px] text-muted-foreground">
            <p v-for="t in VALUE_TYPES" :key="t">
              <span class="font-medium">{{ VALUE_TYPE_LABELS[t] }}</span>
              {{ VALUE_TYPE_USES[t] }}
            </p>
            <p>This cannot change later.</p>
          </div>
        </div>
        <p
          v-if="error"
          role="alert"
          class="text-sm text-destructive"
          data-testid="score-field-error"
        >
          {{ error }}
        </p>
        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            data-testid="score-field-cancel"
            @click="open = false"
            >Cancel</Button
          >
          <Button
            type="submit"
            :disabled="saving || incomplete"
            data-testid="score-field-save"
            >{{ field === null ? "Add field" : "Save" }}</Button
          >
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>
