import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed, ref, watchEffect } from "vue";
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
  keptAfterWrite,
  targetKey,
  type Change,
  type ScoreTarget,
} from "@/lib/annotation";
import { errorMessage } from "@/lib/errors";
import { scoreErrorMessage } from "@/lib/scores";
import {
  getProjectOptions,
  listScoreConfigsOptions,
  listScoresQueryKey,
} from "@/generated/api/@tanstack/vue-query.gen";
import { createScore, deleteScore, listScores } from "@/generated/api/sdk.gen";
import { isNoReply, NO_REPLY, timeLimit, within } from "@/lib/time-limit";
import type { EvalsFieldBody, ScoreBody } from "@/generated/api/types.gen";

/** What the annotation is of, and what limits a save. */
interface AnnotationInput {
  projectId: string;
  environmentId: string;
  target: ScoreTarget;
  /** Only these fields, in this order; by default every annotatable field of the project. */
  fieldIds?: readonly string[];
  /** Set when there is something to move on to, or to say so: with nothing to save, a save only moves on. */
  nextLabel?: string;
  /** Why nothing can be saved now. */
  blocked?: string;
}

/**
 * The reads and writes of the annotation of a target: the fields offered, what the signed-in person already gave,
 * the draft over it, and the save and removal of values. `onSaved` is called when nothing is left unsaved.
 */
export function useAnnotationScores(
  input: AnnotationInput,
  onSaved: () => void,
) {
  const session = useSession();
  const userId = computed(() => session.value?.user.id ?? "");
  const queryClient = useQueryClient();
  const path = computed(() => ({
    projectId: input.projectId,
    environmentId: input.environmentId,
  }));

  const fields = useQuery(
    computed(() =>
      listScoreConfigsOptions({ path: { projectId: input.projectId } }),
    ),
  );
  const project = useQuery(
    computed(() => getProjectOptions({ path: { projectId: input.projectId } })),
  );
  /** A project that stores no text keeps no text value and no comment. */
  const noText = computed(() => project.data.value?.storeText === false);

  /** The fields the form offers, of the active fields of the project. */
  function offeredOf(active: readonly EvalsFieldBody[]): EvalsFieldBody[] {
    const wanted =
      input.fieldIds === undefined
        ? active.filter((f) => f.annotatable)
        : input.fieldIds.flatMap((id) => active.filter((f) => f.id === id));
    const applies = "traceId" in input.target ? "answer" : "conversation";
    return wanted.filter(
      (f) =>
        f.appliesTo === applies && (!noText.value || f.valueType !== "text"),
    );
  }
  const offered = computed(() => offeredOf(fields.data.value ?? []));

  /** The current scores this person gave to the whole target, every page. */
  const mineInput = computed(() => ({
    ...input.target,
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
  const draft = useAnnotationDraft(targetKey(input.target));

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
    () => input.nextLabel !== undefined && unsavedCount.value === 0,
  );
  const canSubmit = computed(
    () =>
      !draft.saving &&
      input.blocked === undefined &&
      (changes.value.length > 0 || nothingPending.value),
  );

  function forget(id: string): void {
    Reflect.deleteProperty(draft.values, id);
    Reflect.deleteProperty(draft.comments, id);
    Reflect.deleteProperty(draft.commenting, id);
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
      body: { ...input.target, scores: sent.map((c) => c.score) },
      signal,
      throwOnError: true,
    });
    const ids = new Set(written.scores.map((s) => s.fieldId));
    queryClient.setQueryData<ScoreBody[]>(mineKey.value, (old) => [
      ...(old ?? []).filter((s) => keptAfterWrite(s, ids)),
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
        unsavedCount.value > 0
          ? " Your other changes are kept: save again."
          : "";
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
      onSaved();
      return;
    }
    await drafts.track(targetKey(input.target), write());
  }

  /** The draft is being written: what was said of an earlier try no longer holds. */
  function begin(): void {
    draft.saving = true;
    draft.failed = undefined;
    draft.refused = false;
  }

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
      if (unsavedCount.value === 0) onSaved();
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

  async function erase(
    field: EvalsFieldBody,
    { removed, settled }: { removed: () => void; settled: () => void },
  ): Promise<boolean> {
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
      removed();
      return true;
    } catch (e) {
      failure.value = isNoReply(e)
        ? NO_REPLY
        : errorMessage(e, "Could not remove the value.");
      return false;
    } finally {
      draft.saving = false;
      settled();
    }
  }

  /** Deletes the saved value of a field: `removed` when it is gone, `settled` also when it could not be. */
  async function remove(
    field: EvalsFieldBody,
    on: { removed: () => void; settled: () => void },
  ): Promise<void> {
    notice.value = "";
    failure.value = "";
    await drafts.track(targetKey(input.target), erase(field, on));
  }

  return {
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
  };
}
