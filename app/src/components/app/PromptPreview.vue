<script setup lang="ts">
/**
 * The final prompt of one turn, with the text in the editor, as a model would get it. No model is called. The turn is
 * chosen by environment, conversation and turn.
 */
import { useMutation, useQuery } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import SelectField from "@/components/views/SelectField.vue";
import { Button } from "@/components/ui/button";
import { errorMessage } from "@/lib/errors";
import { DAY_MS, formatCount, formatDateTime } from "@/lib/format";
import { reasonText } from "@/lib/judges";
import {
  listConversationsOptions,
  listConversationTurnsOptions,
  listEnvironmentsOptions,
  previewEvaluatorPromptMutation,
} from "@/generated/api/@tanstack/vue-query.gen";

const props = defineProps<{
  projectId: string;
  evaluatorId: string;
  instructions: string;
}>();

const environmentId = ref("");
const conversation = ref("");
const turn = ref("");

const environments = useQuery(
  listEnvironmentsOptions({ path: { projectId: props.projectId } }),
);
watch(
  () => environments.data.value,
  (list) => {
    if (environmentId.value === "") environmentId.value = list?.[0]?.id ?? "";
  },
  { immediate: true },
);

/** The conversations of the last 30 days. */
const since = new Date(Date.now() - 30 * DAY_MS).toISOString();
const conversations = useQuery(
  computed(() => ({
    ...listConversationsOptions({
      path: { environmentId: environmentId.value },
      query: { from: since, limit: 20 },
    }),
    enabled: environmentId.value !== "",
  })),
);
const items = computed(() => conversations.data.value?.items ?? []);
watch(
  items,
  (list) => {
    if (!list.some((c) => c.ref === conversation.value))
      conversation.value = list[0]?.ref ?? "";
  },
  { immediate: true },
);

const turns = useQuery(
  computed(() => ({
    ...listConversationTurnsOptions({
      path: {
        environmentId: environmentId.value,
        conversationRef: conversation.value,
      },
      query: { limit: 100 },
    }),
    enabled: conversation.value !== "",
  })),
);
const turnItems = computed(() =>
  conversation.value === "" ? [] : (turns.data.value?.items ?? []),
);
watch(
  turnItems,
  (list) => {
    if (!list.some((t) => t.ref === turn.value))
      turn.value = list[0]?.ref ?? "";
  },
  { immediate: true },
);

const preview = useMutation(previewEvaluatorPromptMutation());
function show(): void {
  if (turn.value === "") return;
  preview.mutate({
    path: {
      projectId: props.projectId,
      environmentId: environmentId.value,
    },
    body: {
      evaluatorId: props.evaluatorId,
      turnRef: turn.value,
      instructions: props.instructions,
    },
  });
}
// A preview of another turn or text would mislead.
watch([turn, () => props.instructions], () => preview.reset());

const environmentOptions = computed(() =>
  (environments.data.value ?? []).map((e) => ({ value: e.id, label: e.name })),
);
const conversationOptions = computed(() =>
  items.value.map((c) => ({
    value: c.ref,
    label: c.title ?? `Conversation of ${formatDateTime(c.lastSeen)}`,
  })),
);
const turnOptions = computed(() =>
  turnItems.value.map((t) => {
    const at = t.startedAt ? `, ${formatDateTime(t.startedAt)}` : "";
    return { value: t.ref, label: `Turn ${t.seq}${at}` };
  }),
);
const empty = computed(
  () => conversations.data.value !== undefined && items.value.length === 0,
);
</script>

<template>
  <div
    class="flex min-w-0 flex-col gap-3 rounded-md border border-border p-3"
    data-testid="judge-preview"
  >
    <p class="text-[13px] text-muted-foreground">
      Choose a turn of the last 30 days. The preview calls no model and sends
      nothing outside ctxflow.
    </p>
    <div class="grid min-w-0 gap-3 sm:grid-cols-3">
      <SelectField
        v-model="environmentId"
        :options="environmentOptions"
        label="Environment"
        testid="judge-preview-environment"
        stacked
      />
      <SelectField
        v-model="conversation"
        :options="conversationOptions"
        label="Conversation"
        testid="judge-preview-conversation"
        trigger-class="[&>span]:truncate"
        stacked
      />
      <SelectField
        v-model="turn"
        :options="turnOptions"
        label="Turn"
        testid="judge-preview-turn"
        stacked
      />
    </div>
    <p v-if="empty" class="text-sm" data-testid="judge-preview-empty">
      This environment has no conversation in the last 30 days.
    </p>
    <p
      v-if="conversations.isError.value || turns.isError.value"
      role="alert"
      class="text-sm text-destructive"
    >
      Could not load the turns.
    </p>
    <div>
      <Button
        type="button"
        variant="outline"
        size="sm"
        :disabled="turn === '' || preview.isPending.value"
        data-testid="judge-preview-show"
        @click="show"
        >Show the final prompt</Button
      >
    </div>
    <p
      v-if="preview.isError.value"
      role="alert"
      class="text-sm text-destructive"
      data-testid="judge-preview-error"
    >
      {{
        errorMessage(
          preview.error.value,
          "Could not build the prompt.",
        ).replace(/^Instructions: /, "Prompt: ")
      }}
    </p>
    <template v-if="preview.data.value">
      <p
        v-if="preview.data.value.skipReason !== null"
        role="status"
        class="text-sm"
        data-testid="judge-preview-skip"
      >
        The judge would skip this turn:
        {{ reasonText(preview.data.value.skipReason) }}.
      </p>
      <template v-else>
        <p role="status" class="text-[13px] text-muted-foreground">
          About {{ formatCount(preview.data.value.inputTokens) }} input tokens.
        </p>
        <pre
          class="max-h-96 overflow-auto rounded-md border border-border p-3 font-mono text-xs [overflow-wrap:anywhere] whitespace-pre-wrap"
          tabindex="0"
          aria-label="Final prompt"
          data-testid="judge-preview-prompt"
          >{{ preview.data.value.prompt }}</pre>
      </template>
    </template>
  </div>
</template>
