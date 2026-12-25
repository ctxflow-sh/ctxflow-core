<script setup lang="ts">
/** Confirms the publication of one version to every conversation of the environment, and sends it. */
import { useMutation } from "@tanstack/vue-query";
import { ref, watch } from "vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import { errorMessage } from "@/lib/errors";
import { publishEffect } from "@/lib/prompts";
import { publishPromptMutation } from "@/generated/api/@tanstack/vue-query.gen";
import type { PromptsLiveBody as Live } from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  promptId: string;
  environment: string;
  live: Live | undefined;
}>();
/** The version that is asked about; null when the dialog is closed. */
const version = defineModel<number | null>({ required: true });
const emit = defineEmits<{ published: [version: number]; failed: [] }>();

const publish = useMutation(publishPromptMutation());
const error = ref("");
const open = ref(false);
/** The last version asked about stays in the text while the dialog closes. */
const asked = ref(0);
watch(version, (next) => {
  open.value = next !== null;
  if (next === null) return;
  asked.value = next;
  error.value = "";
});
watch(open, (isOpen) => {
  if (!isOpen) version.value = null;
});

async function confirm(): Promise<void> {
  error.value = "";
  const sent = asked.value;
  try {
    await publish.mutateAsync({
      path: {
        projectId: props.projectId,
        environmentId: props.environmentId,
        promptId: props.promptId,
      },
      body: { variants: [{ version: sent, weight: 100 }] },
    });
    open.value = false;
    emit("published", sent);
  } catch (e) {
    error.value = errorMessage(e, "Could not publish the version.");
    emit("failed");
  }
}
</script>

<template>
  <ConfirmDialog
    v-model:open="open"
    :title="`Publish v${asked} to ${environment}?`"
    confirm-label="Publish"
    confirm-variant="default"
    loading-label="Publishing…"
    :loading="publish.isPending.value"
    testid="prompt-publish"
    @confirm="confirm"
  >
    <p data-testid="prompt-publish-effect">
      {{ publishEffect(asked, live, environment) }}
    </p>
    <p class="text-muted-foreground">Other environments do not change.</p>
    <p v-if="error" role="alert" class="text-destructive">{{ error }}</p>
  </ConfirmDialog>
</template>
