<script setup lang="ts">
/**
 * The annotation of one answer or of a whole conversation: the fields of the project that apply to it, in their
 * order, filled with what the signed-in person already gave. Saving sends only what changed, in one request; a
 * saved value can be removed. Every field is optional. `Ctrl` or `⌘` + `Enter` saves from any control. What is
 * not saved yet is kept by the page (see `useAnnotationDrafts`). Give it a `key` of the target; `saved` fires
 * when the form is left with nothing unsaved, after a save or without one (see `nextLabel`), for a page that
 * moves on to the next answer.
 */
import { computed, nextTick, ref, useId } from "vue";
import { RouterLink } from "vue-router";
import { ThumbsDown, ThumbsUp } from "@lucide/vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { useAnnotationScores } from "@/composables/useAnnotationScores";
import { valueIn, type ScoreTarget, type Value } from "@/lib/annotation";
import { evalsSettingsPath } from "@/lib/evals";
import type { EvalsFieldBody } from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  target: ScoreTarget;
  title: string;
  /** Only these fields, in this order; by default every annotatable field of the project. */
  fieldIds?: readonly string[];
  submitLabel: string;
  /**
   * For a form a person moves on from: what the button says with nothing to save, when it only moves on.
   */
  nextLabel?: string;
  /** There is nothing to move on to: with nothing to save, this is said in place of the button. */
  lastHint?: string;
  /** Why nothing can be saved now; said next to the button, which does nothing. */
  blocked?: string;
}>();
const emit = defineEmits<{ saved: [] }>();

const uid = useId();
const {
  fields,
  project,
  noText,
  offered,
  mine,
  saved,
  draft,
  unsaved,
  unsavedCount,
  nothingPending,
  canSubmit,
  notice,
  failure,
  forget,
  save,
  remove,
} = useAnnotationScores(props, () => emit("saved"));

const valueOf = (id: string): Value | undefined =>
  draft.values[id] ?? valueIn(saved.value, id);
const commentOf = (id: string): string =>
  draft.comments[id] ?? saved.value.get(id)?.comment ?? "";
const numberOf = (id: string): number | null => {
  const v = valueOf(id);
  return typeof v === "number" ? v : null;
};
const textOf = (id: string): string => {
  const v = valueOf(id);
  return typeof v === "string" ? v : "";
};

const form = ref<HTMLFormElement | null>(null);
const saveButton = ref<InstanceType<typeof Button> | null>(null);
/** For a page that saves by a key: as a press of the button, so nothing while the form shows none. */
function pressSave(): void {
  const el: unknown = saveButton.value?.$el;
  if (el instanceof HTMLElement) el.click();
}
defineExpose({ pressSave });
/** Puts the focus on a control of a field, when the one that had it is gone. */
async function focusField(name: string, selector = ""): Promise<void> {
  await nextTick();
  form.value
    ?.querySelector<HTMLElement>(
      `[data-field="${CSS.escape(name)}"] :is(input, textarea, button)${selector}`,
    )
    ?.focus();
}

function setNumber(id: string, event: Event): void {
  if (event.target instanceof HTMLInputElement)
    draft.values[id] = Number(event.target.value);
}
function choose(id: string, choice: Value): void {
  // Pressing an unsaved choice again takes it back.
  if (draft.values[id] === choice && !saved.value.has(id))
    Reflect.deleteProperty(draft.values, id);
  else draft.values[id] = choice;
}
function clearField(field: EvalsFieldBody): void {
  forget(field.id);
  void focusField(field.name);
}
function addComment(field: EvalsFieldBody): void {
  draft.commenting[field.id] = true;
  void focusField(field.name, '[data-testid="annotation-comment"]');
}

/** What the form says under its button. */
const said = computed(() => {
  if (!draft.saving) return notice.value;
  return draft.refused ? "Still saving: press again in a moment." : "Saving…";
});

const unsavedText = computed(() => {
  if (draft.failed?.noReply)
    return "Your changes got no reply: they may or may not be saved.";
  return unsavedCount.value === 1
    ? "1 field has changes that are not saved."
    : `${unsavedCount.value} fields have changes that are not saved.`;
});

/** The field last asked to be removed: it stays while the dialog closes, so that its text does not change. */
const removing = ref<EvalsFieldBody | null>(null);
/** The confirmation is open: a saved value is only deleted after the person accepts it. */
const removeOpen = ref(false);
/** The field just removed: its button is gone, so the focus goes to its control when the dialog closes. */
let removed: string | null = null;
function askRemove(field: EvalsFieldBody): void {
  if (draft.saving) return;
  removing.value = field;
  removeOpen.value = true;
}
function restoreFocus(event: Event): void {
  if (removed === null) return;
  event.preventDefault();
  void focusField(removed);
  removed = null;
}

async function removeValue(): Promise<void> {
  const field = removing.value;
  if (field === null || draft.saving) return;
  const score = saved.value.get(field.id);
  if (score === undefined) {
    removeOpen.value = false;
    return;
  }
  await remove(field, {
    removed: () => (removed = field.name),
    settled: () => (removeOpen.value = false),
  });
}
</script>

<template>
  <section
    class="flex min-w-0 flex-col gap-4"
    :aria-labelledby="`${uid}-title`"
    data-testid="annotation-form"
  >
    <h3 :id="`${uid}-title`" class="text-sm font-semibold">{{ title }}</h3>
    <div
      v-if="
        fields.isPending.value ||
        project.isPending.value ||
        mine.isPending.value
      "
      class="flex flex-col gap-2"
      aria-busy="true"
    >
      <span class="sr-only">Loading the form…</span>
      <Skeleton v-for="n in 3" :key="n" class="h-14 w-full" />
    </div>
    <ViewError
      v-else-if="
        (fields.isError.value && !fields.data.value) ||
        (mine.isError.value && !mine.data.value)
      "
      what="your annotation"
      @retry="
        () => {
          void fields.refetch();
          void mine.refetch();
        }
      "
    />
    <p
      v-else-if="offered.length === 0"
      class="text-sm text-muted-foreground"
      data-testid="annotation-empty"
    >
      This project has no field to fill here.
      <RouterLink
        :to="evalsSettingsPath(projectId)"
        class="text-primary underline-offset-2 hover:underline"
        >See the annotation fields</RouterLink
      >
    </p>
    <form
      v-else
      ref="form"
      class="flex flex-col gap-4"
      @submit.prevent="save"
      @keydown.ctrl.enter.prevent="save"
      @keydown.meta.enter.prevent="save"
    >
      <p
        v-if="noText"
        class="text-xs text-muted-foreground"
        data-testid="annotation-no-text"
      >
        This project does not store text, so text fields and comments are not
        offered.
      </p>
      <div
        v-for="(f, i) in offered"
        :key="f.id"
        role="group"
        :aria-labelledby="`${uid}-${i}-name`"
        :aria-describedby="f.description ? `${uid}-${i}-help` : undefined"
        class="flex min-w-0 flex-col gap-1.5"
        :data-field="f.name"
        data-testid="annotation-field"
      >
        <div
          class="flex flex-wrap items-center justify-between gap-x-2 gap-y-1"
        >
          <Label
            :id="`${uid}-${i}-name`"
            :for="f.valueType === 'like' ? undefined : `${uid}-${i}-input`"
            class="block max-w-full min-w-0 leading-snug wrap-anywhere"
            >{{ f.name }}</Label
          >
          <span
            v-if="saved.has(f.id)"
            class="ml-auto flex shrink-0 items-center gap-1.5"
          >
            <span
              :id="`${uid}-${i}-remove-note`"
              class="text-xs text-muted-foreground"
              >Deletes earlier values too</span
            >
            <button
              type="button"
              class="min-h-6 rounded-md px-1.5 text-xs underline underline-offset-2 outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
              :aria-label="`Remove your value of ${f.name}`"
              :aria-describedby="`${uid}-${i}-remove-note`"
              :aria-disabled="draft.saving"
              data-testid="annotation-remove"
              @click="askRemove(f)"
            >
              Remove
            </button>
          </span>
          <button
            v-else-if="draft.values[f.id] !== undefined"
            type="button"
            class="min-h-6 shrink-0 rounded-md px-1.5 text-xs text-muted-foreground underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
            :aria-label="`Clear ${f.name}`"
            data-testid="annotation-clear"
            @click="clearField(f)"
          >
            Clear
          </button>
        </div>
        <p
          v-if="unsaved(saved, f.id)"
          class="text-xs font-medium text-warning"
          data-testid="annotation-field-unsaved"
        >
          Not saved
        </p>
        <p
          v-if="f.description"
          :id="`${uid}-${i}-help`"
          class="text-xs break-words text-muted-foreground"
        >
          {{ f.description }}
        </p>
        <div v-if="f.valueType === 'like'" class="flex flex-wrap gap-1.5">
          <Button
            v-for="like in [true, false]"
            :key="String(like)"
            type="button"
            size="sm"
            variant="outline"
            :class="
              valueOf(f.id) === like &&
              'border-primary bg-accent text-accent-foreground dark:border-primary dark:bg-accent'
            "
            :aria-pressed="valueOf(f.id) === like"
            :aria-label="`${like ? 'Like' : 'Dislike'}: ${f.name}`"
            :data-testid="like ? 'annotation-like' : 'annotation-dislike'"
            @click="choose(f.id, like)"
          >
            <component :is="like ? ThumbsUp : ThumbsDown" aria-hidden="true" />
            {{ like ? "Like" : "Dislike" }}
          </Button>
        </div>
        <template v-else-if="f.valueType === 'number'">
          <div class="flex items-center gap-3">
            <input
              :id="`${uid}-${i}-input`"
              type="range"
              min="0"
              max="1"
              step="0.05"
              :value="numberOf(f.id) ?? 0.5"
              :aria-valuetext="numberOf(f.id)?.toFixed(2) ?? 'Not set'"
              :class="[
                'h-6 min-w-0 flex-1 cursor-pointer accent-primary',
                numberOf(f.id) === null && 'opacity-40 grayscale',
              ]"
              data-testid="annotation-number"
              @input="setNumber(f.id, $event)"
              @pointerup="setNumber(f.id, $event)"
            />
            <output
              class="min-w-14 shrink-0 text-right text-sm tabular-nums"
              data-testid="annotation-number-value"
              >{{ numberOf(f.id)?.toFixed(2) ?? "Not set" }}</output
            >
          </div>
          <div class="flex justify-between pr-17 text-xs text-muted-foreground">
            <span>0 No</span><span>1 Yes, fully</span>
          </div>
        </template>
        <Textarea
          v-else
          :id="`${uid}-${i}-input`"
          :model-value="textOf(f.id)"
          data-testid="annotation-text"
          @update:model-value="draft.values[f.id] = String($event)"
        />
        <p
          v-if="saved.get(f.id)?.textExpired"
          class="text-xs text-muted-foreground"
          data-testid="annotation-expired"
        >
          Your earlier text expired and is not shown.
        </p>
        <p
          v-if="
            f.valueType === 'text' &&
            draft.values[f.id] === '' &&
            saved.has(f.id)
          "
          class="text-xs text-muted-foreground"
        >
          An empty box is not saved. Use Remove to delete your text.
        </p>
        <template v-if="f.valueType !== 'text' && !noText">
          <div
            v-if="
              draft.commenting[f.id] ||
              draft.comments[f.id] !== undefined ||
              saved.get(f.id)?.comment
            "
            class="flex flex-col gap-1"
          >
            <Label :for="`${uid}-${i}-comment`" class="text-xs font-normal"
              >Comment (optional)</Label
            >
            <Textarea
              :id="`${uid}-${i}-comment`"
              :model-value="commentOf(f.id)"
              class="min-h-12"
              data-testid="annotation-comment"
              @update:model-value="draft.comments[f.id] = String($event)"
            />
            <p
              v-if="valueOf(f.id) === undefined && commentOf(f.id) !== ''"
              class="text-xs text-warning"
            >
              Give a value: a comment is not saved alone.
            </p>
          </div>
          <button
            v-else
            type="button"
            class="min-h-6 w-fit rounded-md text-xs text-muted-foreground underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
            :aria-label="`Add a comment on ${f.name}`"
            data-testid="annotation-comment-add"
            @click="addComment(f)"
          >
            Add a comment
          </button>
        </template>
      </div>
      <p
        v-if="failure"
        role="alert"
        class="text-sm text-destructive"
        data-testid="annotation-error"
      >
        {{ failure }}
      </p>
      <div class="flex flex-wrap items-center gap-3">
        <p
          v-if="nothingPending && lastHint !== undefined"
          class="text-sm text-muted-foreground"
          data-testid="annotation-last"
        >
          {{ lastHint }}
        </p>
        <Button
          v-else
          ref="saveButton"
          type="submit"
          class="aria-disabled:cursor-not-allowed aria-disabled:opacity-50"
          :aria-disabled="!canSubmit"
          data-testid="annotation-save"
          >{{ nothingPending ? nextLabel : submitLabel }}</Button
        >
        <span
          v-if="!nothingPending || lastHint === undefined"
          class="text-xs text-muted-foreground"
          >Ctrl or ⌘ + Enter</span
        >
      </div>
      <p
        v-if="blocked !== undefined"
        class="text-sm text-warning"
        data-testid="annotation-blocked"
      >
        {{ blocked }}
      </p>
      <p
        v-if="unsavedCount > 0"
        class="text-sm text-warning"
        data-testid="annotation-unsaved"
      >
        {{ unsavedText }}
      </p>
      <p
        role="status"
        :class="[
          'text-sm',
          draft.saving ? 'text-muted-foreground' : 'text-success',
          said === '' && 'sr-only',
        ]"
        data-testid="annotation-notice"
      >
        {{ said }}
      </p>
    </form>
    <ConfirmDialog
      v-model:open="removeOpen"
      title="Remove your value?"
      :description="`Your value of “${removing?.name ?? ''}” is deleted, with its comment and all its earlier values. This cannot be undone.`"
      confirm-label="Remove"
      loading-label="Removing…"
      :loading="draft.saving"
      testid="annotation-remove-confirm"
      @confirm="removeValue"
      @close-auto-focus="restoreFocus"
    />
  </section>
</template>
