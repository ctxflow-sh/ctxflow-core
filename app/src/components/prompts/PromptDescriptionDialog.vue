<script setup lang="ts">
/** The description of a prompt. */
import { useMutation } from "@tanstack/vue-query";
import { ref, useId, watch } from "vue";
import PromptDialog from "@/components/prompts/PromptDialog.vue";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useDialogSubmit } from "@/composables/useDialogSubmit";
import { PROMPT_LABEL_MAX } from "@/lib/prompts";
import { updatePromptMutation } from "@/generated/api/@tanstack/vue-query.gen";

const props = defineProps<{
  projectId: string;
  promptId: string;
  current: string;
}>();
const open = defineModel<boolean>("open", { required: true });
const emit = defineEmits<{ saved: [message: string] }>();

const id = useId();
const description = ref("");
const update = useMutation(updatePromptMutation());
const { error, submit } = useDialogSubmit({
  open,
  blocked: () => update.isPending.value,
  save: async () => {
    await update.mutateAsync({
      path: { projectId: props.projectId, promptId: props.promptId },
      body: { description: description.value },
    });
    return "Description saved.";
  },
  saved: (message) => emit("saved", message),
  fallback: "Could not save the description.",
});

watch(open, (isOpen) => {
  if (!isOpen) return;
  description.value = props.current;
  error.value = "";
});
</script>

<template>
  <PromptDialog
    v-model:open="open"
    title="Edit description"
    description="Shown in the list of prompts."
    submit-label="Save description"
    :blocked="update.isPending.value"
    :error="error"
    :dirty="description !== current"
    :busy="update.isPending.value"
    testid="prompt-description"
    @submit="submit"
  >
    <div class="space-y-1">
      <Label :for="id">Description</Label>
      <Input
        :id="id"
        v-model="description"
        :maxlength="PROMPT_LABEL_MAX"
        autocomplete="off"
        data-testid="prompt-description-input"
      />
    </div>
  </PromptDialog>
</template>
