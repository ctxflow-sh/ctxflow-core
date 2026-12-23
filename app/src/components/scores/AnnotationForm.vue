<script setup lang="ts">
/**
 * The annotation of one answer or of a whole conversation: the fields of the project that apply to it, in their
 * order, filled with what the signed-in person already gave. Saving sends only what changed, in one request; a
 * saved value can be removed. Every field is optional. `Ctrl` or `⌘` + `Enter` saves from any control. What is
 * not saved yet is kept by the page (see `useAnnotationDrafts`). Give it a `key` of the target; `saved` fires
 * when the form is left with nothing unsaved, after a save or without one (see `nextLabel`), for a page that
 * moves on to the next answer.
 */
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed, nextTick, ref, useId, watchEffect } from "vue";
import { RouterLink } from "vue-router";
import { ThumbsDown, ThumbsUp } from "@lucide/vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import {
  useAnnotationDraft,
  useAnnotationDrafts,
} from "@/composables/useAnnotationDrafts";
import { useRereadScores } from "@/composables/useRereadScores";
import { useSession } from "@/composables/useSession";
import {
  byField,
  changesOver,
  dropSent,
  isUnsaved,
  targetKey,
  valueIn,
  type Change,
  type ScoreTarget,
  type Value,
} from "@/lib/annotation";
import { errorMessage } from "@/lib/errors";
import { evalsSettingsPath } from "@/lib/evals";
import { scoreErrorMessage } from "@/lib/scores";
import {
  getProjectOptions,
  listScoreConfigsOptions,
  listScoresQueryKey,
} from "@/generated/api/@tanstack/vue-query.gen";
import { createScore, deleteScore, listScores } from "@/generated/api/sdk.gen";
import { isNoReply, NO_REPLY, timeLimit, within } from "@/lib/time-limit";
import type { EvalsFieldBody, ScoreBody } from "@/generated/api/types.gen";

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
const session = useSession();
const userId = computed(() => session.value?.user.id ?? "");
const queryClient = useQueryClient();
const path = computed(() => ({
  projectId: props.projectId,
  environmentId: props.environmentId,
}));

const fields = useQuery(
  computed(() =>
    listScoreConfigsOptions({ path: { projectId: props.projectId } }),
  ),
);
const project = useQuery(
  computed(() => getProjectOptions({ path: { projectId: props.projectId } })),
);
/** A project that stores no text keeps no text value and no comment. */
const noText = computed(() => project.data.value?.storeText === false);

/** The fields the form offers, of the active fields of the project. */
function offeredOf(active: readonly EvalsFieldBody[]): EvalsFieldBody[] {
  const wanted =
    props.fieldIds === undefined
      ? active.filter((f) => f.annotatable)
      : props.fieldIds.flatMap((id) => active.filter((f) => f.id === id));
  const applies = "traceId" in props.target ? "answer" : "conversation";
  return wanted.filter(
    (f) => f.appliesTo === applies && (!noText.value || f.valueType !== "text"),
  );
}
const offered = computed(() => offeredOf(fields.data.value ?? []));

/** The current scores this person gave to the whole target, every page. */
const mineInput = computed(() => ({
  ...props.target,
  source: "human" as const,
  author: userId.value,
  limit: 100,
}));
const mineKey = computed(() => [
  ...listScoresQueryKey({ path: path.value, query: mineInput.value }),
  "annotation",
]);
/** Every page of them. */
async function readMine(signal: AbortSignal): Promise<ScoreBody[]> {
  const items: ScoreBody[] = [];
  let cursor: string | undefined;
  do {
    const { data } = await listScores({
      path: path.value,
      query: {
        ...mineInput.value,
        ...(cursor === undefined ? {} : { cursor }),
      },
      signal,
      throwOnError: true,
    });
    items.push(...data.items);
    cursor = data.nextCursor ?? undefined;
  } while (cursor !== undefined);
  return items;
}
const mine = useQuery(
  computed(() => ({
    queryKey: mineKey.value,
    enabled: userId.value !== "",
    queryFn: ({ signal }: { signal: AbortSignal }) => readMine(signal),
  })),
);
/** Reads them now, as part of a write and within its limit. */
async function fresh(signal: AbortSignal): Promise<ScoreBody[]> {
  const items = await readMine(signal);
  queryClient.setQueryData(mineKey.value, items);
  return items;
}
const saved = computed(() => byField(mine.data.value ?? []));

const drafts = useAnnotationDrafts();
const draft = useAnnotationDraft(targetKey(props.target));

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

const unsaved = (scores: Map<string, ScoreBody>, id: string): boolean =>
  isUnsaved(draft, scores, id);
const unsavedCount = computed(
  () => offered.value.filter((f) => unsaved(saved.value, f.id)).length,
);

// The page keeps the draft: it says there whether something in it is still to be saved.
watchEffect(() => {
  if (mine.data.value !== undefined && offered.value.length > 0)
    draft.dirty = unsavedCount.value > 0;
});

const changes = computed(() =>
  changesOver(draft, saved.value, offered.value, noText.value),
);
const nothingPending = computed(
  () => props.nextLabel !== undefined && unsavedCount.value === 0,
);
const canSubmit = computed(
  () =>
    !draft.saving &&
    props.blocked === undefined &&
    (changes.value.length > 0 || nothingPending.value),
);

const form = ref<HTMLFormElement | null>(null);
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
function forget(id: string): void {
  Reflect.deleteProperty(draft.values, id);
  Reflect.deleteProperty(draft.comments, id);
  Reflect.deleteProperty(draft.commenting, id);
}
function clearField(field: EvalsFieldBody): void {
  forget(field.id);
  void focusField(field.name);
}
function addComment(field: EvalsFieldBody): void {
  draft.commenting[field.id] = true;
  void focusField(field.name, '[data-testid="annotation-comment"]');
}

const notice = ref("");
const failure = ref("");
const reread = useRereadScores(path.value);

/** Reads again what shows the scores, and drops from the draft what was sent. */
async function send(
  sent: readonly Change[],
  signal: AbortSignal,
): Promise<void> {
  const { data: written } = await createScore({
    path: path.value,
    body: { ...props.target, scores: sent.map((c) => c.score) },
    signal,
    throwOnError: true,
  });
  const ids = new Set(written.scores.map((s) => s.fieldId));
  queryClient.setQueryData<ScoreBody[]>(mineKey.value, (old) => [
    ...(old ?? []).filter((s) => !byField([s]).size || !ids.has(s.fieldId)),
    ...written.scores,
  ]);
  await reread();
  dropSent(draft, sent);
  if (written.commentDropped)
    notice.value =
      "Saved. The comment was not kept: this project does not store text.";
  else if (unsavedCount.value > 0)
    notice.value = "Saved. Some changes are not saved yet.";
  else notice.value = "Annotation saved.";
}

/** A failed save may mean the fields changed: reads them again and says which one is gone. */
async function explain(
  error: unknown,
  sent: readonly Change[],
): Promise<string> {
  await within(fields.refetch());
  const { data } = fields;
  const still = new Set(offeredOf(data.value ?? []).map((f) => f.id));
  const gone = sent.filter((c) => !still.has(c.score.fieldId));
  if (gone.length > 0) {
    const kept =
      unsavedCount.value > 0 ? " Your other changes are kept: save again." : "";
    return `Not saved. No longer offered: ${gone.map((c) => c.name).join(", ")}.${kept}`;
  }
  return scoreErrorMessage(
    error,
    sent.map((c) => c.name),
    "Could not save the annotation.",
  );
}

async function save(): Promise<void> {
  if (draft.saving) draft.refused = true;
  if (!canSubmit.value) return;
  notice.value = "";
  failure.value = "";
  if (nothingPending.value) {
    emit("saved");
    return;
  }
  await drafts.track(targetKey(props.target), write());
}

/** The draft is being written: what was said of an earlier try no longer holds. */
function begin(): void {
  draft.saving = true;
  draft.failed = undefined;
  draft.refused = false;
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

/** Sends what changed; false when it was not saved. */
async function write(): Promise<boolean> {
  begin();
  const signal = timeLimit();
  let sent: Change[] = [];
  try {
    // Another tab may have saved since: what was not touched here is sent as it is now.
    const now = byField(await fresh(signal));
    sent = changesOver(draft, now, offered.value, noText.value);
    const ids = new Set(sent.map((c) => c.score.fieldId));
    const left = offered.value.some(
      (f) => !ids.has(f.id) && unsaved(now, f.id),
    );
    if (left && sent.length === 0)
      notice.value =
        "Nothing was saved: a comment needs a value, and a text cannot be emptied.";
    else if (sent.length > 0) await send(sent, signal);
    else {
      // An earlier write with no reply can have saved it: what shows scores is read again.
      await reread();
      notice.value = "Nothing to save.";
    }
    // Only with nothing left unsaved may the page move on.
    if (unsavedCount.value === 0) emit("saved");
    return true;
  } catch (e) {
    const noReply = isNoReply(e);
    failure.value = noReply ? NO_REPLY : await explain(e, sent);
    draft.failed = { message: failure.value, noReply };
    return false;
  } finally {
    draft.saving = false;
  }
}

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
  notice.value = "";
  failure.value = "";
  await drafts.track(targetKey(props.target), erase(field));
}

async function erase(field: EvalsFieldBody): Promise<boolean> {
  begin();
  const signal = timeLimit();
  const before = [draft.values[field.id], draft.comments[field.id]];
  try {
    // Read now: a removal that got no reply can have been done.
    const score = byField(await fresh(signal)).get(field.id);
    if (score !== undefined)
      await deleteScore({
        path: { ...path.value, scoreId: score.id },
        signal,
        throwOnError: true,
      });
    await reread();
    if (
      draft.values[field.id] === before[0] &&
      draft.comments[field.id] === before[1]
    )
      forget(field.id);
    notice.value = `Removed your value of ${field.name} and its earlier values.`;
    removed = field.name;
    return true;
  } catch (e) {
    failure.value = isNoReply(e)
      ? NO_REPLY
      : errorMessage(e, "Could not remove the value.");
    return false;
  } finally {
    draft.saving = false;
    removeOpen.value = false;
  }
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
