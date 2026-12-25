<script setup lang="ts">
/**
 * Confirms the publication of one version to every conversation of the environment, and sends it. What it says ends is
 * read when the question is asked: Publish waits for that read.
 */
import { useMutation, useQueryClient } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import { Button } from "@/components/ui/button";
import { errorMessage } from "@/lib/errors";
import { isOnlyLive, liveIn, publishEffect } from "@/lib/prompts";
import {
  getPromptQueryKey,
  publishPromptMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import { getPrompt } from "@/generated/api/sdk.gen";
import type { PromptsPromptBody as Prompt } from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  promptId: string;
  environment: string;
}>();
/** The version that is asked about; null when the dialog is closed. */
const version = defineModel<number | null>({ required: true });
const emit = defineEmits<{ published: [version: number]; failed: [] }>();

const client = useQueryClient();
const publish = useMutation(publishPromptMutation());
const error = ref("");
const open = computed(() => version.value !== null);
const sending = ref(false);
/** The last version asked about stays in the text while the dialog closes. */
const asked = ref(0);

/** The prompt as read for this question; null until that read ends well. */
const fresh = ref<Prompt | null>(null);
const unread = ref(false);
/** Only the answer of the last read counts. */
let reads = 0;
async function read(): Promise<void> {
  const mine = ++reads;
  fresh.value = null;
  unread.value = false;
  const path = { projectId: props.projectId, promptId: props.promptId };
  try {
    const { data } = await getPrompt({ path, throwOnError: true });
    if (mine !== reads) return;
    fresh.value = data;
    client.setQueryData(getPromptQueryKey({ path }), data);
  } catch {
    if (mine === reads) unread.value = true;
  }
}
/** What the read says is live in the environment. */
const live = computed(() =>
  liveIn(fresh.value ?? undefined, props.environmentId),
);
const effect = computed(() =>
  fresh.value === null
    ? null
    : publishEffect(asked.value, live.value, props.environment),
);
const nothingToDo = computed(() => isOnlyLive(asked.value, live.value));

watch(version, (next) => {
  if (next === null) return;
  asked.value = next;
  error.value = "";
  void read();
});
/** The dialog stays while its request runs: the answer must have a place to be told. */
function setOpen(next: boolean): void {
  if (!next && !sending.value) version.value = null;
}

async function confirm(): Promise<void> {
  error.value = "";
  sending.value = true;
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
    sending.value = false;
    setOpen(false);
    emit("published", sent);
  } catch (e) {
    sending.value = false;
    error.value = errorMessage(e, "Could not publish the version.");
    emit("failed");
    await read();
  }
}
</script>

<template>
  <ConfirmDialog
    :open="open"
    :title="`Publish v${asked} to ${environment}?`"
    confirm-label="Publish"
    confirm-variant="default"
    loading-label="Publishing…"
    :loading="sending"
    :confirm-disabled="effect === null || nothingToDo"
    testid="prompt-publish"
    @update:open="setOpen"
    @confirm="confirm"
  >
    <div v-if="unread" role="alert" class="flex flex-col items-start gap-2">
      <p class="text-destructive">
        Could not read what is live in {{ environment }}.
      </p>
      <Button
        type="button"
        variant="outline"
        size="sm"
        data-testid="prompt-publish-reread"
        @click="read"
        >Try again</Button
      >
    </div>
    <p v-else data-testid="prompt-publish-effect" :aria-busy="effect === null">
      {{ effect ?? `Reading what is live in ${environment}…` }}
    </p>
    <p class="text-muted-foreground">Other environments do not change.</p>
    <p v-if="error" role="alert" class="text-destructive">{{ error }}</p>
  </ConfirmDialog>
</template>
