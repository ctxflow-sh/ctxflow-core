<script setup lang="ts">
/**
 * The prompt of one judge: the text in use, saving it as a new version, going back to the ctxflow prompt, its earlier
 * versions and the preview with a turn; and its default model. Without the permission it only reads.
 */
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed, onUnmounted, ref, watch } from "vue";
import JudgeDefaultModel from "@/components/app/JudgeDefaultModel.vue";
import PromptEditor from "@/components/app/PromptEditor.vue";
import PromptPreview from "@/components/app/PromptPreview.vue";
import { Button } from "@/components/ui/button";
import { usePersonName } from "@/composables/usePersonName";
import { errorMessage } from "@/lib/errors";
import { ctxflowVersionsNote } from "@/lib/judges";
import { formatDateTime } from "@/lib/format";
import {
  listEvaluatorsQueryKey,
  listEvaluatorVersionsOptions,
  updateEvaluatorMutation,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { EvalsEvaluatorBody as Judge } from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  judge: Judge;
  canConfigure: boolean;
}>();

const emit = defineEmits<{ dirty: [value: boolean] }>();

const queryClient = useQueryClient();
const person = usePersonName();
const text = ref(props.judge.instructions);
const notice = ref("");
const failure = ref("");
// A new text of the server does not write over what the person is typing.
watch(
  () => props.judge.instructions,
  (next, before) => {
    if (text.value === before) text.value = next;
  },
);
watch(text, () => (failure.value = ""));

const versions = useQuery(
  listEvaluatorVersionsOptions({
    path: { projectId: props.projectId, evaluatorId: props.judge.id },
  }),
);
/** The versions a person wrote; the ctxflow texts have their own button. */
const written = computed(() =>
  (versions.data.value ?? []).filter((v) => v.source === "project"),
);

const versionsNote = computed(() =>
  ctxflowVersionsNote(versions.data.value ?? []),
);
const update = useMutation(updateEvaluatorMutation());
const blank = computed(() => text.value.trim() === "");
const changed = computed(() => text.value !== props.judge.instructions);
const modelChanged = ref(false);
watch(
  () => (props.canConfigure && changed.value) || modelChanged.value,
  (dirty) => emit("dirty", dirty),
  { immediate: true },
);
onUnmounted(() => emit("dirty", false));
const custom = computed(() => props.judge.promptSource === "project");

/** Saves a text; an empty one means the ctxflow prompt, which the field then shows. */
async function save(instructions: string): Promise<void> {
  notice.value = "";
  failure.value = "";
  try {
    const saved = await update.mutateAsync({
      path: { projectId: props.projectId, evaluatorId: props.judge.id },
      body: { instructions },
    });
    text.value = saved.instructions;
    notice.value =
      saved.version === undefined
        ? "The judge uses the ctxflow prompt again."
        : `Saved. The judge uses version ${saved.version.version}.`;
    await Promise.all([
      queryClient.invalidateQueries({
        queryKey: listEvaluatorsQueryKey({
          path: { projectId: props.projectId },
        }),
      }),
      versions.refetch(),
    ]);
  } catch (e) {
    failure.value = errorMessage(e, "Could not save the prompt.").replaceAll(
      "Instructions: ",
      "Prompt: ",
    );
  }
}

const previewing = ref(false);
</script>

<template>
  <div
    class="flex min-w-0 flex-col gap-3 border-t border-border px-3.5 py-3"
    data-testid="judge-prompt-editor"
  >
    <p class="text-sm" data-testid="judge-prompt-source">
      In use:
      <strong class="font-semibold">{{
        judge.version === undefined
          ? "the ctxflow prompt"
          : `the prompt of this project, version ${judge.version.version}`
      }}</strong>
    </p>
    <p
      v-if="judge.version !== undefined && versionsNote !== ''"
      class="text-[13px] text-muted-foreground"
      data-testid="judge-prompt-versions-note"
    >
      {{ versionsNote }} Your prompts take the other numbers.
    </p>
    <PromptEditor
      v-model="text"
      :readonly="!canConfigure"
      :disabled="update.isPending.value"
      :invalid="failure !== ''"
    >
      <template #hint>
        <template v-if="canConfigure && judge.builtIn">
          Leave it empty to use the ctxflow prompt.
        </template>
      </template>
      <p
        v-if="failure"
        role="alert"
        class="text-sm text-destructive"
        data-testid="judge-prompt-error"
      >
        {{ failure }}
      </p>
      <p
        role="status"
        class="text-sm text-success empty:hidden"
        data-testid="judge-prompt-notice"
      >
        {{ notice }}
      </p>
      <div class="flex flex-wrap gap-2">
        <Button
          v-if="canConfigure"
          type="button"
          size="sm"
          :disabled="update.isPending.value || !changed"
          data-testid="judge-prompt-save"
          @click="save(text)"
          >{{
            blank && judge.builtIn
              ? "Save and use the ctxflow prompt"
              : "Save as a new version"
          }}</Button
        >
        <Button
          v-if="canConfigure"
          type="button"
          variant="outline"
          size="sm"
          :aria-expanded="previewing"
          data-testid="judge-prompt-preview"
          @click="previewing = !previewing"
          >Preview with a turn</Button
        >
        <Button
          v-if="canConfigure && judge.builtIn"
          type="button"
          variant="outline"
          size="sm"
          :disabled="update.isPending.value || (!custom && !changed)"
          data-testid="judge-prompt-restore"
          @click="save('')"
          >Use the ctxflow prompt</Button
        >
      </div>
    </PromptEditor>

    <JudgeDefaultModel
      :project-id="projectId"
      :judge="judge"
      @dirty="modelChanged = $event"
    />

    <PromptPreview
      v-if="previewing"
      :project-id="projectId"
      :evaluator-id="judge.id"
      :instructions="text"
    />

    <details v-if="written.length > 0" data-testid="judge-prompt-versions">
      <summary class="cursor-pointer text-sm">
        Versions of this project ({{ written.length }})
      </summary>
      <ul class="mt-2 divide-y divide-border rounded-md border border-border">
        <li
          v-for="v in written"
          :key="v.id"
          class="flex flex-col gap-1 px-3 py-2 text-[13px]"
          data-testid="judge-prompt-version"
          :data-version="v.version"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <span
              >Version {{ v.version }} · {{ person(v.createdBy) }} ·
              {{ formatDateTime(v.createdAt) }}
              <template v-if="v.id === judge.version?.id">
                · in use</template
              ></span
            >
            <Button
              v-if="canConfigure"
              type="button"
              variant="outline"
              size="xs"
              :aria-label="`Copy version ${v.version} to the editor`"
              data-testid="judge-prompt-version-use"
              @click="text = v.instructions"
              >Copy to the editor</Button
            >
          </div>
          <details>
            <summary class="cursor-pointer text-muted-foreground">
              Show the text
            </summary>
            <pre
              class="mt-1 max-h-60 overflow-auto font-mono text-xs [overflow-wrap:anywhere] whitespace-pre-wrap"
              tabindex="0"
              >{{ v.instructions }}</pre>
          </details>
        </li>
      </ul>
    </details>
  </div>
</template>
