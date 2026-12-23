<script setup lang="ts">
/**
 * A chat with its annotation panel, the same on a conversation, on a turn that has none and in a queue. The
 * chat loads in pages as it is scrolled; the first answer that can be annotated is selected on open. Below
 * `lg` the panel is a sheet from below. The page provides the drafts (see `useAnnotationDrafts`).
 */
import { useQuery } from "@tanstack/vue-query";
import {
  useEventListener,
  useIntersectionObserver,
  useMediaQuery,
} from "@vueuse/core";
import { computed, nextTick, ref, watch } from "vue";
import ChatPanel from "@/components/chat/ChatPanel.vue";
import ChatTurn from "@/components/chat/ChatTurn.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Button } from "@/components/ui/button";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetTitle,
} from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { useAnnotationDrafts } from "@/composables/useAnnotationDrafts";
import type { Chat } from "@/composables/useChat";
import { useOrgRole } from "@/composables/useOrgRole";
import { useSession } from "@/composables/useSession";
import { listScoreConfigsOptions } from "@/generated/api/@tanstack/vue-query.gen";
import type { AnalyticsChatTurn } from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  chat: Chat;
  /** The trace ids that can be annotated here; by default every answer. */
  answerable?: readonly string[];
  /** The whole conversation can be annotated here. */
  conversationOpen: boolean;
  /** Only these fields are asked of an answer. */
  fieldIds?: readonly string[];
  /** Why nothing can be saved now. */
  blocked?: string;
  /** Scores of others are hidden. */
  blind: boolean;
  /** The turn to open on. */
  startTurn?: string | null;
}>();

const { can } = useOrgRole();
const annotate = computed(() => can({ score: ["annotate"] }));
const session = useSession();
const userId = computed(() => session.value?.user.id ?? "");
const drafts = useAnnotationDrafts();

const turns = computed(() => props.chat.turns.value);
const head = computed(() => props.chat.head.value);
const storeText = computed(() => head.value?.storeText ?? true);
const retentionDays = computed(() => head.value?.retentionDays ?? 0);

const isAnswerable = (turn: AnalyticsChatTurn): boolean =>
  props.answerable === undefined || props.answerable.includes(turn.traceId);
/** Why an answer cannot be annotated here; null when it can. */
const contextOf = (turn: AnalyticsChatTurn): string | null =>
  annotate.value && !isAnswerable(turn) ? "Context: not to annotate" : null;

const picked = ref<string | null>(null);
const selected = computed(
  () =>
    turns.value.find((t) => t.traceId === picked.value) ??
    turns.value.find((t) => t.turnRef === props.startTurn) ??
    turns.value.find(isAnswerable) ??
    turns.value[0],
);
// The answers to annotate can be past the pages read so far.
watch(
  [turns, () => props.answerable, () => props.chat.query.isFetching.value],
  ([loaded, wanted, busy]) => {
    if (busy || !wanted?.length || loaded.some(isAnswerable)) return;
    if (props.chat.query.hasNextPage.value)
      void props.chat.query.fetchNextPage();
  },
  { immediate: true },
);

const small = useMediaQuery("(max-width: 1023px)");
const sheet = ref(false);
const opened = ref<{ traceId: string; what: string } | null>(null);
const openedWhat = computed(() =>
  opened.value !== null && opened.value.traceId === selected.value?.traceId
    ? opened.value.what
    : null,
);

function select(turn: AnalyticsChatTurn): void {
  picked.value = turn.traceId;
  opened.value = null;
  sheet.value = true;
}
function open(turn: AnalyticsChatTurn, what: string): void {
  picked.value = turn.traceId;
  opened.value = { traceId: turn.traceId, what };
  sheet.value = true;
}
const root = ref<HTMLElement | null>(null);
const turnElement = (traceId: string): HTMLElement | null =>
  root.value?.querySelector(`[data-trace="${CSS.escape(traceId)}"]`) ?? null;
/** Leaves what was opened; the keyboard goes back to the chip it came from. */
async function back(): Promise<void> {
  const from = opened.value;
  opened.value = null;
  if (from === null) return;
  await nextTick();
  if (!small.value)
    turnElement(from.traceId)
      ?.querySelector<HTMLElement>(`[data-chip="${from.what}"]`)
      ?.focus();
}
useEventListener(window, "keydown", (event: KeyboardEvent) => {
  if (event.key !== "Escape" || openedWhat.value === null) return;
  event.preventDefault();
  void back();
});
function sheetEscape(event: Event): void {
  if (openedWhat.value !== null) event.preventDefault();
}

/** After a save: the next answer to annotate, in view. */
async function next(): Promise<void> {
  const from = selected.value;
  if (from === undefined) return;
  const after = (): AnalyticsChatTurn | undefined =>
    turns.value
      .slice(turns.value.findIndex((t) => t.traceId === from.traceId) + 1)
      .find(isAnswerable);
  if (after() === undefined && props.chat.query.hasNextPage.value)
    await props.chat.query.fetchNextPage();
  const found = after();
  if (found === undefined) return;
  picked.value = found.traceId;
  await nextTick();
  turnElement(found.traceId)?.scrollIntoView({
    block: "start",
    behavior: "smooth",
  });
}

// The thumbs under an answer fill the first like field that is asked.
const configs = useQuery(
  computed(() => ({
    ...listScoreConfigsOptions({ path: { projectId: props.projectId } }),
    enabled: annotate.value,
  })),
);
const likeField = computed(() => {
  const all = (configs.data.value ?? []).filter(
    (f) =>
      f.valueType === "like" &&
      f.appliesTo === "answer" &&
      f.archivedAt === null,
  );
  const asked = props.fieldIds;
  return asked === undefined
    ? all.find((f) => f.annotatable)
    : all.find((f) => asked.includes(f.id));
});
function savedLike(turn: AnalyticsChatTurn): boolean | undefined {
  return (
    turn.scores.find(
      (s) =>
        s.fieldId === likeField.value?.id &&
        s.source === "human" &&
        s.author === userId.value &&
        s.spanId === null &&
        s.itemRef === null,
    )?.like ?? undefined
  );
}
/** What the thumbs of an answer show; null when it has none. */
function likeOf(turn: AnalyticsChatTurn): boolean | undefined | null {
  const field = likeField.value;
  if (!annotate.value || field === undefined || !isAnswerable(turn))
    return null;
  const typed = drafts.of(turn.traceId).values[field.id];
  return typeof typed === "boolean" ? typed : savedLike(turn);
}
function setLike(turn: AnalyticsChatTurn, value: boolean): void {
  const field = likeField.value;
  const shown = likeOf(turn);
  if (field === undefined || shown === null) return;
  picked.value = turn.traceId;
  opened.value = null;
  const { values } = drafts.of(turn.traceId);
  if (shown === value || savedLike(turn) === value)
    Reflect.deleteProperty(values, field.id);
  else values[field.id] = value;
}
const unsaved = computed(() => new Set(drafts.touched()));

const others = (turn: AnalyticsChatTurn) =>
  props.blind
    ? []
    : turn.scores.filter(
        (s) => s.source !== "human" || s.author !== userId.value,
      );

const bottom = ref<HTMLElement | null>(null);
const atBottom = ref(false);
useIntersectionObserver(bottom, (entries) => {
  atBottom.value = entries.at(-1)?.isIntersecting ?? false;
});
// A page can hold few turns: the next one is read for as long as the end stays in view.
watch([atBottom, () => props.chat.query.isFetching.value], ([seen, busy]) => {
  const { query } = props.chat;
  if (seen && !busy && query.hasNextPage.value && !query.isError.value)
    void query.fetchNextPage();
});
// A chat opened on a turn shows it, once.
let shownStart = false;
watch(
  turns,
  async (loaded) => {
    const start = loaded.find((t) => t.turnRef === props.startTurn);
    if (shownStart || start === undefined) return;
    shownStart = true;
    await nextTick();
    turnElement(start.traceId)?.scrollIntoView({ block: "start" });
  },
  { immediate: true },
);

const panel = computed(() => {
  const turn = selected.value;
  if (turn === undefined) return null;
  return {
    projectId: props.projectId,
    environmentId: props.environmentId,
    turn,
    conversationRef: head.value?.conversationRef ?? null,
    storeText: storeText.value,
    retentionDays: retentionDays.value,
    opened: openedWhat.value,
    annotate: annotate.value,
    answerOpen: isAnswerable(turn),
    conversationOpen: props.conversationOpen,
    context:
      annotate.value && !isAnswerable(turn)
        ? "This answer is context: it is not to be annotated here."
        : null,
    fieldIds: props.fieldIds,
    blocked: props.blocked,
    blind: props.blind,
  };
});

/** For the keys of a page: like or dislike of the selected answer. */
function like(value: boolean): void {
  if (selected.value !== undefined) setLike(selected.value, value);
}
/** Saves the form of the selected answer and moves on, as its button does. */
function save(): void {
  document
    .querySelector<HTMLElement>(
      '[data-testid="chat-answer-scores"] [data-testid="annotation-save"]',
    )
    ?.click();
}
defineExpose({ like, save });
</script>

<template>
  <div
    class="grid min-w-0 flex-1 content-start lg:min-h-0 lg:grid-cols-[minmax(0,1fr)_20rem] lg:grid-rows-[minmax(0,1fr)] lg:content-stretch"
    data-testid="chat-workspace"
  >
    <div ref="root" class="flex min-w-0 flex-col lg:min-h-0">
      <div class="min-w-0 flex-1 px-4 pt-5 pb-8 sm:px-6 lg:overflow-y-auto">
        <ViewError
          v-if="chat.query.isError.value && turns.length === 0"
          what="the chat"
          @retry="void chat.query.refetch()"
        />
        <div
          v-else-if="chat.query.isPending.value"
          class="flex flex-col gap-3"
          data-testid="chat-loading"
        >
          <Skeleton class="h-10 w-1/2 self-end" />
          <Skeleton class="h-32 w-full" />
        </div>
        <div v-else class="flex flex-col gap-6">
          <Button
            v-if="chat.query.hasPreviousPage.value"
            variant="outline"
            size="sm"
            class="self-center"
            :disabled="chat.query.isFetchingPreviousPage.value"
            data-testid="chat-earlier"
            @click="void chat.query.fetchPreviousPage()"
            >Show earlier turns</Button
          >
          <p
            v-if="turns.length === 0"
            class="text-sm text-muted-foreground"
            data-testid="chat-empty"
          >
            There is nothing to show: no turn is stored.
          </p>
          <ChatTurn
            v-for="t in turns"
            :key="t.traceId"
            class="scroll-mt-4"
            :turn="t"
            :store-text="storeText"
            :retention-days="retentionDays"
            :selected="t.traceId === selected?.traceId"
            :opened="t.traceId === selected?.traceId ? openedWhat : null"
            :like="likeOf(t)"
            :unsaved="unsaved.has(t.traceId)"
            :context="contextOf(t)"
            :annotate="annotate"
            :others="others(t)"
            @select="select(t)"
            @like="(v) => setLike(t, v)"
            @open="(what) => open(t, what)"
          />
          <div ref="bottom" aria-hidden="true" />
          <Button
            v-if="chat.query.hasNextPage.value"
            variant="outline"
            size="sm"
            class="self-center"
            :disabled="chat.query.isFetchingNextPage.value"
            data-testid="chat-more"
            @click="void chat.query.fetchNextPage()"
            >{{
              chat.query.isFetchingNextPage.value
                ? "Loading…"
                : "Show more turns"
            }}</Button
          >
        </div>
      </div>
      <slot name="footer" />
    </div>

    <aside
      v-if="!small"
      class="min-w-0 border-l border-border bg-card p-4 lg:overflow-y-auto"
      aria-label="Annotation"
    >
      <ChatPanel v-if="panel" v-bind="panel" @back="back" @saved="next" />
    </aside>
    <Sheet v-else v-model:open="sheet">
      <SheetContent
        side="bottom"
        class="max-h-[80dvh] gap-0 overflow-y-auto p-4"
        data-testid="chat-sheet"
        @escape-key-down="sheetEscape"
      >
        <SheetTitle class="sr-only">Annotation</SheetTitle>
        <SheetDescription class="sr-only"
          >The annotation of the selected answer.</SheetDescription
        >
        <ChatPanel v-if="panel" v-bind="panel" @back="back" @saved="next" />
      </SheetContent>
    </Sheet>
  </div>
</template>
