<script setup lang="ts">
/**
 * A chat with its annotation panel, the same on a conversation, on a turn that has none and in a queue. The
 * chat loads in pages as it is scrolled; the first answer that can be annotated is selected on open. Where
 * it would leave the chat too narrow, the panel is a sheet from below. The page provides the drafts (see `useAnnotationDrafts`).
 */
import { useQuery } from "@tanstack/vue-query";
import {
  useElementSize,
  useEventListener,
  useIntersectionObserver,
} from "@vueuse/core";
import { computed, nextTick, ref, watch } from "vue";
import type { RouteLocationRaw } from "vue-router";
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
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import type { ChatLinkContext } from "@/lib/chat-links";
import type { SignalId } from "#shared/capabilities";
import { useAnnotationDrafts } from "@/composables/useAnnotationDrafts";
import type { Chat } from "@/composables/useChat";
import { useOrgRole } from "@/composables/useOrgRole";
import { useQuickLike } from "@/composables/useQuickLike";
import { useSession } from "@/composables/useSession";
import { scoreValueText } from "@/lib/scores";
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
  /** The scores of others cannot be consulted yet. */
  blind: boolean;
  /** The turn to open on. */
  startTurn?: string | null;
  /** The signals the environment measures: what a page of the app can show. */
  has: (needs: readonly SignalId[]) => boolean;
  /** The links of the panel open in a new tab, so that the place here is kept. */
  newTab?: boolean;
  /** What comes after the last answer to annotate. */
  afterLast?: string;
  /** A person who cannot annotate can open the panel of an answer where it is a sheet. */
  readerButton?: boolean;
}>();

const { can } = useOrgRole();
const annotate = computed(() => can({ score: ["annotate"] }));
/** What the side panel is called: a person who cannot annotate only reads scores there. */
const panelName = computed(() => (annotate.value ? "Annotation" : "Scores"));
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
const root = ref<HTMLElement | null>(null);
/** The width the chat needs beside the panel, in pixels: under it, the panel is a sheet. */
const BESIDE_FROM = 800;
const grid = ref<HTMLElement | null>(null);
const { width } = useElementSize(grid);
const small = computed(() => width.value > 0 && width.value < BESIDE_FROM);
const sheet = ref(false);
const opened = ref<{ traceId: string; what: string } | null>(null);
const openedWhat = computed(() =>
  opened.value !== null && opened.value.traceId === selected.value?.traceId
    ? opened.value.what
    : null,
);

/** The control that asked for the panel: the focus goes back to it when the sheet closes. */
let asker: HTMLElement | null = null;
const panelElement = ref<HTMLElement | null>(null);
/** The panel of the selected answer, in the side column or in the sheet. */
const answerPanel = ref<InstanceType<typeof ChatPanel> | null>(null);
/** Counts what the person picked: a move that had to wait gives way to it. */
let choices = 0;
function show(traceId: string): void {
  choices++;
  asker =
    document.activeElement instanceof HTMLElement
      ? document.activeElement
      : null;
  picked.value = traceId;
  sheet.value = true;
}
/** Puts the focus where the annotation of the selected answer starts. */
async function focusPanel(): Promise<void> {
  await nextTick();
  panelElement.value
    ?.querySelector<HTMLElement>('[data-testid="chat-answer-scores"]')
    ?.focus({ preventScroll: true });
}
function select(turn: AnalyticsChatTurn): void {
  opened.value = null;
  show(turn.traceId);
  if (!small.value) void focusPanel();
}
function open(turn: AnalyticsChatTurn, what: string): void {
  opened.value = { traceId: turn.traceId, what };
  show(turn.traceId);
}
function returnFocus(event: Event): void {
  event.preventDefault();
  const fallback = selected.value
    ? turnElement(selected.value.traceId)?.querySelector<HTMLElement>(
        '[data-testid="chat-select"], [data-testid="chat-about-answer"]',
      )
    : null;
  (asker?.isConnected ? asker : fallback)?.focus({ preventScroll: true });
}
const turnElement = (traceId: string): HTMLElement | null =>
  root.value?.querySelector(`[data-trace="${CSS.escape(traceId)}"]`) ?? null;
/** Leaves what was opened; the keyboard goes back to the chip it came from. */
async function back(): Promise<void> {
  const from = opened.value;
  opened.value = null;
  if (from === null) return;
  // In the sheet the chip is behind it: the focus goes to the annotation that is shown again.
  if (small.value) return focusPanel();
  await nextTick();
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

/** The next answer to annotate, among those loaded. */
const answerAfter = (from: AnalyticsChatTurn): AnalyticsChatTurn | undefined =>
  turns.value
    .slice(turns.value.findIndex((t) => t.traceId === from.traceId) + 1)
    .find(isAnswerable);

function reveal(turn: AnalyticsChatTurn): void {
  turnElement(turn.traceId)?.scrollIntoView({
    block: "start",
    behavior: "smooth",
  });
}

/** The next page is being read to move on. */
const moving = ref(false);
/** A key was pressed meanwhile, and was not taken. */
const refused = ref(false);
const loading = computed(() => {
  if (!moving.value) return "";
  return refused.value
    ? "Still loading the next answer: press again in a moment."
    : "Loading the next answer…";
});
/** Reads pages until there is an answer after this one; false when the person did something else meanwhile. */
async function readOn(from: AnalyticsChatTurn): Promise<boolean> {
  const { query } = props.chat;
  const chosen = choices;
  let failed = false;
  moving.value = true;
  refused.value = false;
  while (answerAfter(from) === undefined && query.hasNextPage.value && !failed)
    failed = (await query.fetchNextPage({ cancelRefetch: false })).isError;
  moving.value = false;
  return choices === chosen && !drafts.touched().includes(from.traceId);
}

/** Moves to the next answer to annotate, in view; after the last one, stays. */
async function next(): Promise<void> {
  const from = selected.value;
  if (from === undefined || moving.value) return;
  if (answerAfter(from) === undefined && !(await readOn(from))) return;
  const found = answerAfter(from);
  if (found === undefined) return;
  picked.value = found.traceId;
  await nextTick();
  reveal(found);
  await focusPanel();
}

/** Reads the turns before the first one, and leaves what is on screen where it was. */
async function earlier(): Promise<void> {
  const first = turns.value[0];
  if (first === undefined) return;
  const top = (): number =>
    turnElement(first.traceId)?.getBoundingClientRect().top ?? 0;
  const before = top();
  await props.chat.query.fetchPreviousPage();
  await nextTick();
  const moved = top() - before;
  const scroller = scroll.value;
  if (scroller && scroller.scrollHeight > scroller.clientHeight)
    scroller.scrollTop += moved;
  else window.scrollBy(0, moved);
}
const scroll = ref<HTMLElement | null>(null);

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
const { states: quick, set: quickSave } = useQuickLike(
  { projectId: props.projectId, environmentId: props.environmentId },
  () => userId.value,
  () => props.blocked === undefined,
);
/** The person's own score of the field of the thumbs, as the chat has it. */
const savedScore = (turn: AnalyticsChatTurn) =>
  turn.scores.find(
    (s) =>
      s.fieldId === likeField.value?.id &&
      s.source === "human" &&
      s.author === userId.value &&
      s.spanId === null &&
      s.itemRef === null,
  );
/** What the thumbs of an answer show; null when it has none. */
function likeOf(turn: AnalyticsChatTurn): boolean | undefined | null {
  if (!annotate.value || likeField.value === undefined || !isAnswerable(turn))
    return null;
  return quick.get(turn.traceId)?.value ?? savedScore(turn)?.like ?? undefined;
}
/** One click on a thumb is the whole action: it saves. */
function setLike(turn: AnalyticsChatTurn, value: boolean): void {
  const field = likeField.value;
  if (field === undefined || likeOf(turn) === null) return;
  choices++;
  picked.value = turn.traceId;
  opened.value = null;
  if (props.blocked !== undefined) return;
  void quickSave(turn.traceId, field.id, value);
}
/**
 * What an answer says of its last click. It ends when its value was changed by other means, and Undo is
 * offered only where the thumbs act.
 */
function quickOf(turn: AnalyticsChatTurn) {
  const state = quick.get(turn.traceId);
  if (state === undefined || state.busy || state.failed) return state;
  if (state.scoreId !== undefined && savedScore(turn)?.id !== state.scoreId)
    return undefined;
  return props.blocked === undefined && likeOf(turn) !== null
    ? state
    : { ...state, undo: undefined };
}
/** The button of Undo goes away: the keyboard stays on the thumbs of the answer. */
function undo(turn: AnalyticsChatTurn): void {
  const action = quickOf(turn)?.undo;
  if (action === undefined || props.blocked !== undefined) return;
  turnElement(turn.traceId)
    ?.querySelector<HTMLElement>('[data-testid="chat-like"]')
    ?.focus({ preventScroll: true });
  void action();
}
const unsaved = computed(() => new Set(drafts.touched()));

/**
 * The person's other values on an answer, in short words. The chat has their scores only, and what the thumbs
 * show is not said again.
 */
function ownOf(turn: AnalyticsChatTurn): string[] {
  if (!annotate.value) return [];
  const thumbs = likeOf(turn) === null ? undefined : likeField.value?.id;
  return turn.scores
    .filter(
      (s) =>
        s.source === "human" &&
        s.author === userId.value &&
        s.spanId === null &&
        s.itemRef === null &&
        s.fieldId !== thumbs,
    )
    .map((s) =>
      s.valueType === "text"
        ? s.field
        : `${s.field} ${scoreValueText(s).toLowerCase()}`,
    );
}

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
    // By its turn: two turns can share a trace.
    root.value
      ?.querySelector(`[data-turn="${CSS.escape(start.turnRef)}"]`)
      ?.scrollIntoView({ block: "start" });
  },
  { immediate: true },
);

const pathOf = useEnvPathOf();
const links = computed<ChatLinkContext>(() => ({
  pathOf,
  has: props.has,
  conversationRef: head.value?.conversationRef ?? null,
  blind: props.blind,
}));

/** A turn of a conversation opens in its Detail tab; one without keeps its own address. */
function costTo(turn: AnalyticsChatTurn): RouteLocationRaw {
  const conversation = head.value?.conversationRef ?? null;
  return conversation === null
    ? { path: pathOf(`turns/${turn.turnRef}`), query: { cost: "1" } }
    : {
        path: pathOf(`conversations/${conversation}`),
        query: { view: "detail", turn: turn.turnRef, cost: "1" },
      };
}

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
    lastHint:
      answerAfter(turn) === undefined && !props.chat.query.hasNextPage.value
        ? (props.afterLast ?? "This is the last answer.")
        : undefined,
    conversationOpen: props.conversationOpen,
    context:
      annotate.value && !isAnswerable(turn)
        ? "This answer is context: it is not to be annotated here."
        : null,
    fieldIds: props.fieldIds,
    blocked: props.blocked,
    blind: props.blind,
    links: links.value,
    newTab: props.newTab === true,
  };
});

/**
 * A key acts on the answer seen as selected when it is pressed, and on nothing while that answer is being
 * saved or the next one is read: it is never kept for later.
 */
function refuses(): boolean {
  const turn = selected.value;
  const draft = turn === undefined ? undefined : drafts.of(turn.traceId);
  if (draft?.saving) draft.refused = true;
  else if (moving.value) refused.value = true;
  else return false;
  return true;
}
/** For the keys of a page: like or dislike of the selected answer. */
function like(value: boolean): void {
  if (!refuses() && selected.value !== undefined)
    setLike(selected.value, value);
}
/**
 * As the button of the form of the selected answer: saves what is pending and moves on. With nothing pending
 * it moves at once, also before the form is read.
 */
function save(): void {
  const turn = selected.value;
  if (turn === undefined || !annotate.value || !isAnswerable(turn)) return;
  if (props.blocked !== undefined || refuses()) return;
  if (!drafts.touched().includes(turn.traceId)) return void next();
  answerPanel.value?.pressSave();
}

/** Answers whose save failed: said wherever the person is by then. */
const notSaved = computed(() =>
  turns.value.flatMap((t) => {
    if (!unsaved.value.has(t.traceId)) return [];
    const { failed } = drafts.of(t.traceId);
    return failed === undefined ? [] : [{ turn: t, failed }];
  }),
);
function goTo(turn: AnalyticsChatTurn): void {
  choices++;
  opened.value = null;
  picked.value = turn.traceId;
  reveal(turn);
  void focusPanel();
}
defineExpose({ like, save, refuses });
</script>

<template>
  <div
    ref="grid"
    :class="[
      'grid min-w-0 flex-1 content-start lg:min-h-0 lg:grid-rows-[minmax(0,1fr)] lg:content-stretch',
      !small && 'grid-cols-[minmax(0,1fr)_20rem]',
    ]"
    data-testid="chat-workspace"
  >
    <div ref="root" class="flex min-w-0 flex-col lg:min-h-0">
      <div
        ref="scroll"
        class="relative min-w-0 flex-1 px-4 pt-5 pb-8 sm:px-6 lg:overflow-y-auto"
      >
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
            @click="earlier"
            >Show earlier turns</Button
          >
          <p
            v-if="turns.length === 0"
            class="text-sm text-muted-foreground"
            data-testid="chat-empty"
          >
            There is nothing to show: no turn is stored.
          </p>
          <p
            v-if="chat.query.isFetchPreviousPageError.value"
            role="alert"
            class="self-center text-sm text-destructive"
            data-testid="chat-earlier-failed"
          >
            Could not load the earlier turns. Try again.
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
            :quick="quickOf(t)"
            :frozen="blocked !== undefined"
            :sheet="small"
            :annotate="annotate"
            :reader-button="readerButton === true"
            :own="ownOf(t)"
            :cost-to="costTo(t)"
            :new-tab="newTab"
            @select="select(t)"
            @like="(v) => setLike(t, v)"
            @undo="undo(t)"
            @open="(what) => open(t, what)"
          />
          <p
            v-if="chat.query.isFetchNextPageError.value"
            role="alert"
            class="self-center text-sm text-destructive"
            data-testid="chat-more-failed"
          >
            Could not load more turns. Try again.
          </p>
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
      <div class="sticky bottom-0 z-10">
        <p
          role="status"
          :class="
            loading === ''
              ? 'sr-only'
              : 'border-t border-border bg-background px-4 py-2 text-sm text-muted-foreground'
          "
          data-testid="chat-next-loading"
        >
          {{ loading }}
        </p>
        <p
          v-for="{ turn, failed } in notSaved"
          :key="turn.traceId"
          role="alert"
          class="flex flex-wrap items-center gap-x-2 border-t border-border bg-background px-4 py-2 text-sm text-destructive"
          data-testid="chat-save-failed"
        >
          {{
            failed.noReply
              ? `No reply for your annotation of answer ${turn.seq}: it may or may not have been saved.`
              : `Your annotation of answer ${turn.seq} was not saved: ${failed.message}`
          }}
          <Button
            variant="link"
            size="sm"
            class="h-auto min-h-6 p-0"
            @click="goTo(turn)"
            >Show answer {{ turn.seq }}</Button
          >
        </p>
        <slot name="footer" />
      </div>
    </div>

    <aside
      v-if="!small"
      ref="panelElement"
      class="min-w-0 border-l border-border bg-card p-4 lg:overflow-y-auto"
      :aria-label="panelName"
    >
      <ChatPanel
        v-if="panel"
        ref="answerPanel"
        v-bind="panel"
        @back="back"
        @saved="next"
      />
    </aside>
    <Sheet v-else v-model:open="sheet">
      <SheetContent
        side="bottom"
        class="max-h-[80dvh] gap-0 overflow-y-auto p-4"
        data-testid="chat-sheet"
        @escape-key-down="sheetEscape"
        @close-auto-focus="returnFocus"
      >
        <SheetTitle class="sr-only">{{ panelName }}</SheetTitle>
        <SheetDescription class="sr-only"
          >The {{ panelName.toLowerCase() }} of the selected
          answer.</SheetDescription
        >
        <div ref="panelElement">
          <ChatPanel
            v-if="panel"
            ref="answerPanel"
            v-bind="panel"
            @back="back"
            @saved="next"
          />
        </div>
      </SheetContent>
    </Sheet>
  </div>
</template>
