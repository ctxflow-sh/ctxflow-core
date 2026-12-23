<script setup lang="ts">
/**
 * "Your annotation" of one trace: the annotatable fields of the project in their order, filled with what the
 * signed-in person already gave. Saving sends only what changed, in one request; a saved value can be removed.
 * Every field is optional. `Ctrl` or `⌘` + `Enter` saves from any control. Give it a `key` of the trace, so
 * another trace starts clean; `saved` fires after a save, for a page that moves on to the next trace.
 */
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed, nextTick, ref, useId } from "vue";
import { RouterLink } from "vue-router";
import { ThumbsDown, ThumbsUp } from "@lucide/vue";
import ViewError from "@/components/views/ViewError.vue";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { useSession } from "@/composables/useSession";
import { errorMessage } from "@/lib/errors";
import {
  createScoreMutation,
  deleteScoreMutation,
  listScoreConfigsOptions,
  listScoresQueryKey,
} from "@/generated/api/@tanstack/vue-query.gen";
import { listScores } from "@/generated/api/sdk.gen";
import type { EvalsFieldBody, ScoreBody } from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  traceId: string;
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
const offered = computed(() =>
  (fields.data.value ?? []).filter((f) => f.annotatable),
);
/** The current scores this person gave to the whole trace, every page. */
const mine = useQuery(
  computed(() => {
    const query = {
      traceId: props.traceId,
      source: "human" as const,
      author: userId.value,
      limit: 100,
    };
    return {
      queryKey: [
        ...listScoresQueryKey({ path: path.value, query }),
        "annotation",
      ],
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
const saved = computed(
  () =>
    new Map(
      (mine.data.value ?? [])
        .filter((s) => s.spanId === null && s.itemRef === null)
        .map((s) => [s.fieldId, s]),
    ),
);

type Value = number | boolean | string;
/** What the person changed and has not saved, by field. */
const values = ref<Record<string, Value>>({});
const comments = ref<Record<string, string>>({});
/** Fields whose comment box is open with no comment yet. */
const commenting = ref<Record<string, boolean>>({});

function savedValue(fieldId: string): Value | undefined {
  const s = saved.value.get(fieldId);
  return s?.number ?? s?.like ?? s?.text ?? undefined;
}
const valueOf = (id: string): Value | undefined =>
  values.value[id] ?? savedValue(id);
const commentOf = (id: string): string =>
  comments.value[id] ?? saved.value.get(id)?.comment ?? "";
const numberOf = (id: string): number | null => {
  const v = valueOf(id);
  return typeof v === "number" ? v : null;
};
const textOf = (id: string): string => {
  const v = valueOf(id);
  return typeof v === "string" ? v : "";
};

/** The scores a save sends: a value or comment other than the saved one, of a field with a value. */
const changes = computed(() =>
  offered.value.flatMap((f) => {
    const value = valueOf(f.id);
    if (value === undefined || value === "") return [];
    const comment = commentOf(f.id).trim();
    if (
      value === savedValue(f.id) &&
      comment === (saved.value.get(f.id)?.comment ?? "")
    )
      return [];
    return [
      {
        fieldId: f.id,
        ...(typeof value === "number" ? { number: value } : {}),
        ...(typeof value === "boolean" ? { like: value } : {}),
        ...(typeof value === "string" ? { text: value } : {}),
        ...(comment === "" ? {} : { comment }),
      },
    ];
  }),
);

function setNumber(id: string, event: Event): void {
  if (event.target instanceof HTMLInputElement)
    values.value[id] = Number(event.target.value);
}
function choose(id: string, choice: Value): void {
  // Pressing an unsaved choice again takes it back.
  if (values.value[id] === choice && !saved.value.has(id))
    Reflect.deleteProperty(values.value, id);
  else values.value[id] = choice;
}
function forget(id: string): void {
  Reflect.deleteProperty(values.value, id);
  Reflect.deleteProperty(comments.value, id);
  Reflect.deleteProperty(commenting.value, id);
}

const notice = ref("");
const failure = ref("");
const create = useMutation(createScoreMutation());
const remove = useMutation(deleteScoreMutation());
const busy = computed(() => create.isPending.value || remove.isPending.value);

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

async function save(): Promise<void> {
  const scores = changes.value;
  if (busy.value || scores.length === 0) return;
  notice.value = "";
  failure.value = "";
  try {
    const written = await create.mutateAsync({
      path: path.value,
      body: { traceId: props.traceId, scores },
    });
    await reread();
    for (const s of scores) forget(s.fieldId);
    notice.value = written.commentDropped
      ? "Saved. The comment was not kept: this project does not store text."
      : "Annotation saved.";
    emit("saved");
  } catch (e) {
    failure.value = errorMessage(e, "Could not save the annotation.");
  }
}

const form = ref<HTMLFormElement | null>(null);
async function removeValue(field: EvalsFieldBody): Promise<void> {
  const score = saved.value.get(field.id);
  if (busy.value || score === undefined) return;
  notice.value = "";
  failure.value = "";
  try {
    await remove.mutateAsync({ path: { ...path.value, scoreId: score.id } });
    await reread();
    forget(field.id);
    notice.value = `Removed your value of ${field.name}.`;
    // The Remove button is gone: the focus goes to the first control of its field.
    await nextTick();
    form.value
      ?.querySelector<HTMLElement>(
        `[data-field="${CSS.escape(field.name)}"] :is(input, textarea, button)`,
      )
      ?.focus();
  } catch (e) {
    failure.value = errorMessage(e, "Could not remove the value.");
  }
}
</script>

<template>
  <section
    class="flex min-w-0 flex-col gap-4"
    :aria-labelledby="`${uid}-title`"
    data-testid="annotation-form"
  >
    <h2 :id="`${uid}-title`" class="text-sm font-semibold">Your annotation</h2>
    <div
      v-if="fields.isPending.value || mine.isPending.value"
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
      This project has no field to fill.
      <RouterLink
        :to="`/projects/${encodeURIComponent(projectId)}/settings/evals`"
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
        <div class="flex items-center justify-between gap-2">
          <Label
            :id="`${uid}-${i}-name`"
            :for="f.valueType === 'like' ? undefined : `${uid}-${i}-input`"
            class="min-w-0 break-words"
            >{{ f.name }}</Label
          >
          <button
            v-if="saved.has(f.id)"
            type="button"
            class="min-h-6 shrink-0 rounded-md px-1.5 text-xs text-muted-foreground underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
            :aria-label="`Remove your value of ${f.name}`"
            :disabled="busy"
            data-testid="annotation-remove"
            @click="removeValue(f)"
          >
            Remove
          </button>
          <button
            v-else-if="values[f.id] !== undefined"
            type="button"
            class="min-h-6 shrink-0 rounded-md px-1.5 text-xs text-muted-foreground underline-offset-2 outline-none hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
            :aria-label="`Clear ${f.name}`"
            data-testid="annotation-clear"
            @click="forget(f.id)"
          >
            Clear
          </button>
        </div>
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
          @update:model-value="values[f.id] = String($event)"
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
            f.valueType === 'text' && values[f.id] === '' && saved.has(f.id)
          "
          class="text-xs text-muted-foreground"
        >
          An empty box is not saved. Use Remove to delete your text.
        </p>
        <template v-if="f.valueType !== 'text'">
          <div
            v-if="commenting[f.id] || saved.get(f.id)?.comment"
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
              @update:model-value="comments[f.id] = String($event)"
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
            @click="commenting[f.id] = true"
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
          :disabled="busy || changes.length === 0"
          data-testid="annotation-save"
          >Save annotation</Button
        >
        <span class="text-xs text-muted-foreground">Ctrl or ⌘ + Enter</span>
      </div>
      <p
        role="status"
        :class="['text-sm text-success', notice === '' && 'sr-only']"
        data-testid="annotation-notice"
      >
        {{ notice }}
      </p>
    </form>
  </section>
</template>
