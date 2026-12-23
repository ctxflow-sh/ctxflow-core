<script setup lang="ts">
/**
 * "Your annotation" of one trace: the annotatable fields of the project in their order, filled with what the
 * signed-in person already gave. Saving sends only what changed, in one request; a saved value can be removed.
 * Every field is optional. `Ctrl` or `⌘` + `Enter` saves from any control. What is not saved yet is kept by
 * the page (see `useAnnotationDrafts`). Give it a `key` of the trace; `saved` fires after a save that leaves
 * nothing unsaved, for a page that moves on to the next trace. A page with `handOver` writes the scores itself.
 */
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed, nextTick, ref, useId } from "vue";
import { RouterLink } from "vue-router";
import { ThumbsDown, ThumbsUp } from "@lucide/vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { useAnnotationDraft } from "@/composables/useAnnotationDrafts";
import { useSession } from "@/composables/useSession";
import { errorMessage } from "@/lib/errors";
import { evalsSettingsPath } from "@/lib/evals";
import { scoreErrorMessage } from "@/lib/scores";
import {
  createScoreMutation,
  deleteScoreMutation,
  getProjectOptions,
  listScoreConfigsOptions,
  listScoresQueryKey,
} from "@/generated/api/@tanstack/vue-query.gen";
import { listScores } from "@/generated/api/sdk.gen";
import type {
  EvalsFieldBody,
  EvalsNewScore,
  ScoreBody,
} from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  traceId: string;
  /** Only these fields, in this order; by default every annotatable field of the project. */
  fieldIds?: readonly string[];
  /** Save also works with nothing to send, and fires `saved`: the trace is done as it is. */
  allowUnchanged?: boolean;
  /** Why nothing can be saved now; said next to the button, which does nothing. */
  blocked?: string;
  /**
   * Writes the scores in place of the form, for a page that does more in the same request. It gets every filled
   * value, changed or not. Null when nothing was written: the form keeps what it has.
   */
  handOver?: (
    scores: EvalsNewScore[],
  ) => Promise<{ scores: ScoreBody[]; commentDropped: boolean } | null>;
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
  // This form scores a trace: fields of conversations are not for it.
  return wanted.filter(
    (f) =>
      f.appliesTo === "answer" && (!noText.value || f.valueType !== "text"),
  );
}
const offered = computed(() => offeredOf(fields.data.value ?? []));

/** The current scores this person gave to the whole trace, every page. */
const mineInput = computed(() => ({
  traceId: props.traceId,
  source: "human" as const,
  author: userId.value,
  limit: 100,
}));
const mineKey = computed(() => [
  ...listScoresQueryKey({ path: path.value, query: mineInput.value }),
  "annotation",
]);
const mine = useQuery(
  computed(() => {
    const query = mineInput.value;
    return {
      queryKey: mineKey.value,
      enabled: userId.value !== "",
      queryFn: async ({ signal }: { signal: AbortSignal }) => {
        const items: ScoreBody[] = [];
        let cursor: string | undefined;
        do {
          const { data } = await listScores({
            path: path.value,
            query: { ...query, ...(cursor === undefined ? {} : { cursor }) },
            signal,
            throwOnError: true,
          });
          items.push(...data.items);
          cursor = data.nextCursor ?? undefined;
        } while (cursor !== undefined);
        return items;
      },
    };
  }),
);
const onTrace = (s: ScoreBody): boolean =>
  s.spanId === null && s.itemRef === null;
const byField = (scores: readonly ScoreBody[]) =>
  new Map(scores.filter(onTrace).map((s) => [s.fieldId, s]));
const saved = computed(() => byField(mine.data.value ?? []));

type Value = number | boolean | string;
const draft = useAnnotationDraft(props.traceId);

function valueIn(
  scores: Map<string, ScoreBody>,
  id: string,
): Value | undefined {
  const s = scores.get(id);
  return s?.number ?? s?.like ?? s?.text ?? undefined;
}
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

/** A value or comment of the draft that is not what is saved. */
function unsaved(scores: Map<string, ScoreBody>, id: string): boolean {
  const value = draft.values[id];
  const comment = draft.comments[id];
  return (
    (value !== undefined && value !== valueIn(scores, id)) ||
    (comment !== undefined &&
      comment.trim() !== (scores.get(id)?.comment ?? ""))
  );
}
const unsavedCount = computed(
  () => offered.value.filter((f) => unsaved(saved.value, f.id)).length,
);

/**
 * The scores a save sends over `scores`: what was changed here, on a field that has a value; with `all`, every
 * field that has one.
 */
function changesOver(scores: Map<string, ScoreBody>, all = false) {
  return offered.value.flatMap((f) => {
    const value = draft.values[f.id] ?? valueIn(scores, f.id);
    if (value === undefined || value === "" || !(all || unsaved(scores, f.id)))
      return [];
    // What was not touched here goes as it is saved now, so it is not cleared.
    const comment = (
      draft.comments[f.id] ??
      scores.get(f.id)?.comment ??
      ""
    ).trim();
    return [
      {
        name: f.name,
        score: {
          fieldId: f.id,
          ...(typeof value === "number" ? { number: value } : {}),
          ...(typeof value === "boolean" ? { like: value } : {}),
          ...(typeof value === "string" ? { text: value } : {}),
          ...(comment === "" || noText.value ? {} : { comment }),
        },
      },
    ];
  });
}
const changes = computed(() => changesOver(saved.value));
const canSave = computed(
  () =>
    !draft.saving &&
    props.blocked === undefined &&
    (changes.value.length > 0 || props.allowUnchanged === true),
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
const create = useMutation(createScoreMutation());
const remove = useMutation(deleteScoreMutation());

/** Reads again everything that shows the scores of the trace. */
async function reread(): Promise<void> {
  await Promise.all(
    [
      listScoresQueryKey({ path: path.value }),
      [{ _id: "getTurn" }],
      [{ _id: "getTrace" }],
    ].map((queryKey) => queryClient.invalidateQueries({ queryKey })),
  );
}

type Change = ReturnType<typeof changesOver>[number];

/** Drops from the draft what was sent; what was changed meanwhile stays, unsaved. */
function drop(sent: readonly Change[]): void {
  for (const { score } of sent) {
    const { fieldId: id } = score;
    if (draft.values[id] === (score.number ?? score.like ?? score.text))
      Reflect.deleteProperty(draft.values, id);
    if (draft.comments[id]?.trim() === (score.comment ?? ""))
      Reflect.deleteProperty(draft.comments, id);
  }
}

/** False when nothing was written. */
async function send(sent: readonly Change[]): Promise<boolean> {
  const scores = sent.map((c) => c.score);
  const written =
    props.handOver === undefined
      ? await create.mutateAsync({
          path: path.value,
          body: { traceId: props.traceId, scores },
        })
      : await props.handOver(scores);
  if (written === null) return false;
  const ids = new Set(written.scores.map((s) => s.fieldId));
  queryClient.setQueryData<ScoreBody[]>(mineKey.value, (old) => [
    ...(old ?? []).filter((s) => !onTrace(s) || !ids.has(s.fieldId)),
    ...written.scores,
  ]);
  await reread();
  drop(sent);
  if (written.commentDropped)
    notice.value =
      "Saved. The comment was not kept: this project does not store text.";
  else if (unsavedCount.value > 0)
    notice.value = "Saved. Some changes are not saved yet.";
  else notice.value = "Annotation saved.";
  return true;
}

/** A failed save may mean the fields changed: reads them again and says which one is gone. */
async function explain(
  error: unknown,
  sent: readonly Change[],
): Promise<string> {
  const { data } = await fields.refetch();
  const still = new Set(offeredOf(data ?? []).map((f) => f.id));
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
  if (!canSave.value) return;
  notice.value = "";
  failure.value = "";
  draft.saving = true;
  let sent: Change[] = [];
  try {
    // Another tab may have saved since: what was not touched here is sent as it is now.
    const fresh = await mine.refetch({ throwOnError: true });
    const now = byField(fresh.data ?? []);
    const whole = props.handOver !== undefined;
    sent = changesOver(now, whole);
    const ids = new Set(sent.map((c) => c.score.fieldId));
    // A page that closes the trace with this save must not leave anything behind.
    const left = offered.value.some(
      (f) => !ids.has(f.id) && unsaved(now, f.id),
    );
    if (left && (whole || sent.length === 0))
      notice.value =
        "Nothing was saved: a comment needs a value, and a text cannot be emptied.";
    else if (sent.length > 0) {
      if (!(await send(sent))) return;
    } else if (whole) {
      notice.value = "Fill at least one field, or skip the turn.";
      return;
    } else notice.value = "Nothing to save.";
    // Only a trace with nothing left unsaved is done: a page may leave it.
    if (unsavedCount.value === 0) emit("saved");
  } catch (e) {
    failure.value = await explain(e, sent);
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
  draft.saving = true;
  const before = [draft.values[field.id], draft.comments[field.id]];
  try {
    await remove.mutateAsync({ path: { ...path.value, scoreId: score.id } });
    await reread();
    if (
      draft.values[field.id] === before[0] &&
      draft.comments[field.id] === before[1]
    )
      forget(field.id);
    notice.value = `Removed your value of ${field.name} and its earlier values.`;
    removed = field.name;
  } catch (e) {
    failure.value = errorMessage(e, "Could not remove the value.");
  } finally {
    draft.saving = false;
    removeOpen.value = false;
  }
}
const saving = computed(() => draft.saving);
/** For a page that has put right what a save failed on: what was typed stays. */
function clearFailure(): void {
  failure.value = "";
}
defineExpose({ unsavedCount, saving, clearFailure });
</script>

<template>
  <section
    class="flex min-w-0 flex-col gap-4"
    :aria-labelledby="`${uid}-title`"
    data-testid="annotation-form"
  >
    <h2 :id="`${uid}-title`" class="text-sm font-semibold">Your annotation</h2>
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
      v-else-if="offered.length === 0 && !allowUnchanged"
      class="text-sm text-muted-foreground"
      data-testid="annotation-empty"
    >
      This project has no field to fill.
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
        <Button
          type="submit"
          class="aria-disabled:cursor-not-allowed aria-disabled:opacity-50"
          :aria-disabled="!canSave"
          :data-testid="handOver ? 'queue-save-next' : 'annotation-save'"
          >{{ handOver ? "Save and next" : "Save annotation" }}</Button
        >
        <slot name="actions" />
        <span v-if="!handOver" class="text-xs text-muted-foreground"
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
        {{
          unsavedCount === 1
            ? "1 field has changes that are not saved."
            : `${unsavedCount} fields have changes that are not saved.`
        }}
      </p>
      <p
        role="status"
        :class="['text-sm text-success', notice === '' && 'sr-only']"
        data-testid="annotation-notice"
      >
        {{ notice }}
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
