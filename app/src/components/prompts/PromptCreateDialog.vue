<script setup lang="ts">
/** A new prompt with its first version. */
import { useMutation } from "@tanstack/vue-query";
import { computed, reactive, useId, watch } from "vue";
import PromptDialog from "@/components/prompts/PromptDialog.vue";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { useDialogSubmit } from "@/composables/useDialogSubmit";
import {
  PROMPT_LABEL_MAX,
  PROMPT_NAME_PATTERN,
  textLengthProblem,
} from "@/lib/prompts";
import { createPromptMutation } from "@/generated/api/@tanstack/vue-query.gen";
import type { PromptsPromptBody as Prompt } from "@/generated/api/types.gen";

const props = defineProps<{ projectId: string }>();
const open = defineModel<boolean>("open", { required: true });
const emit = defineEmits<{ created: [prompt: Prompt] }>();

const id = useId();
const form = reactive({ name: "", description: "", text: "", note: "" });
const create = useMutation(createPromptMutation());

const nameProblem = computed(() =>
  form.name === "" || PROMPT_NAME_PATTERN.test(form.name)
    ? ""
    : "Start with a lowercase letter or a digit. Then use lowercase letters, digits, dots, dashes and underscores.",
);
const textProblem = computed(() => textLengthProblem(form.text));
const blocked = computed(
  () =>
    create.isPending.value ||
    form.name === "" ||
    form.text === "" ||
    nameProblem.value !== "" ||
    textProblem.value !== "",
);

let created: Prompt | null = null;
const { error, submit } = useDialogSubmit({
  open,
  blocked: () => blocked.value,
  save: async () => {
    created = await create.mutateAsync({
      path: { projectId: props.projectId },
      body: { ...form },
    });
    return `Prompt "${created.name}" created.`;
  },
  saved: () => {
    if (created !== null) emit("created", created);
  },
  fallback: "Could not create the prompt.",
});

watch(open, (isOpen) => {
  if (!isOpen) return;
  Object.assign(form, { name: "", description: "", text: "", note: "" });
  error.value = "";
});
</script>

<template>
  <PromptDialog
    v-model:open="open"
    title="New prompt"
    description="Creates the prompt and its version 1. It publishes nothing."
    :submit-label="create.isPending.value ? 'Creating…' : 'Create prompt'"
    :blocked="blocked"
    :error="error"
    :dirty="Object.values(form).some((v) => v !== '')"
    :busy="create.isPending.value"
    testid="prompt-create"
    @submit="submit"
  >
    <div class="space-y-1">
      <Label :for="`${id}-name`">Name</Label>
      <Input
        :id="`${id}-name`"
        v-model="form.name"
        maxlength="128"
        autocomplete="off"
        spellcheck="false"
        placeholder="support-answer"
        :aria-invalid="nameProblem !== ''"
        :aria-describedby="`${id}-name-hint`"
        data-testid="prompt-create-name"
      />
      <p
        :id="`${id}-name-hint`"
        class="text-[13px]"
        :class="nameProblem ? 'text-destructive' : 'text-muted-foreground'"
      >
        {{ nameProblem || "Your code asks for the prompt by this name." }}
      </p>
    </div>
    <div class="space-y-1">
      <Label :for="`${id}-description`">Description (optional)</Label>
      <Input
        :id="`${id}-description`"
        v-model="form.description"
        :maxlength="PROMPT_LABEL_MAX"
        autocomplete="off"
        data-testid="prompt-create-description"
      />
    </div>
    <div class="space-y-1">
      <Label :for="`${id}-text`">Text</Label>
      <Textarea
        :id="`${id}-text`"
        v-model="form.text"
        class="max-h-[40vh] min-h-40 font-mono text-[13px] md:text-[13px]"
        spellcheck="false"
        :aria-invalid="textProblem !== ''"
        data-testid="prompt-create-text"
      />
      <p v-if="textProblem" class="text-[13px] text-destructive">
        {{ textProblem }}
      </p>
    </div>
    <div class="space-y-1">
      <Label :for="`${id}-note`">Note of version 1 (optional)</Label>
      <Input
        :id="`${id}-note`"
        v-model="form.note"
        :maxlength="PROMPT_LABEL_MAX"
        autocomplete="off"
        data-testid="prompt-create-note"
      />
    </div>
  </PromptDialog>
</template>
