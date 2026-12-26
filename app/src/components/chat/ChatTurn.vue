<script setup lang="ts">
/** One turn of a chat: the question, and under the answer its thinking, what it read and its scores. */
import { ExternalLink, ThumbsDown, ThumbsUp } from "@lucide/vue";
import { computed } from "vue";
import { RouterLink, type RouteLocationRaw } from "vue-router";
import CutText from "@/components/chat/CutText.vue";
import MarkdownText from "@/components/chat/MarkdownText";
import OriginalLink from "@/components/chat/OriginalLink.vue";
import CostAmount from "@/components/views/CostAmount.vue";
import { Button } from "@/components/ui/button";
import { useWholeText } from "@/composables/useWholeText";
import { questionReason, textReason, truncatedNote } from "@/lib/turn-text";
import { formatAmount, spokenMinimum } from "@/lib/usd";
import type {
  AnalyticsChatText,
  AnalyticsChatTurn,
} from "@/generated/api/types.gen";

const props = defineProps<{
  turn: AnalyticsChatTurn;
  storeText: boolean;
  retentionDays: number;
  selected: boolean;
  /** What is opened in the panel from this turn: `chunk-<i>`, `tool-<i>` or `original-<text>`. */
  opened: string | null;
  /** The like or dislike shown as pressed; undefined when there is none, null when there are no thumbs. */
  like: boolean | undefined | null;
  /** The person marked something on this answer that is not saved. */
  unsaved: boolean;
  /** What the last click on a thumb did. */
  quick?: { busy: boolean; message: string; failed: boolean; undo?: unknown };
  /** Nothing can be saved now. */
  frozen: boolean;
  /** The panel is a sheet: a selected answer needs a way to open it. */
  sheet: boolean;
  /** Why this answer cannot be annotated here; null when it can or when the person annotates nothing. */
  context: string | null;
  annotate: boolean;
  /** A person who cannot annotate gets a button to the panel, where it is a sheet. */
  readerButton: boolean;
  /** What else the person scored on this answer, in short words. */
  own: string[];
  /** The turn in Detail, with the calculation of its cost open. */
  costTo: RouteLocationRaw;
  /** The pages of an answer open in a new tab: the place is kept (a queue). */
  newTab?: boolean;
}>();
const emit = defineEmits<{
  select: [];
  like: [value: boolean];
  undo: [];
  open: [what: string];
}>();

const { asked, query, whole } = useWholeText(() => props.turn.turnRef);
const texts = computed(() => ({
  question: whole.value?.prompt ?? props.turn.question,
  answer: whole.value?.answer ?? props.turn.answer,
  thinking: whole.value?.thinking ?? props.turn.thinking,
}));
const cut = (name: "question" | "answer" | "thinking"): boolean =>
  props.turn[name].cut && whole.value === undefined;
const loading = computed(() => asked.value && query.isFetching.value);
function readWhole(): void {
  if (asked.value) void query.refetch();
  else asked.value = true;
}

const reason = (
  text:
    | AnalyticsChatText
    | {
        state: AnalyticsChatText["state"];
        bytes: number | null;
        text: string | null;
        key: string | null;
        receivedAt: string | null;
      },
): string | null => textReason(text, props.storeText, props.retentionDays);

/** What a screen reader says of the link; null when the turn has no amount. */
const costLabel = computed(() => {
  const cost = props.turn.cost;
  if (cost === null || cost.amount === null) return null;
  const said =
    cost.status === "partial"
      ? `Cost of ${spokenMinimum(cost.amount)}`
      : `Cost ${formatAmount(cost.amount)}`;
  const where = props.newTab ? " (opens in a new tab)" : "";
  return `${said} of answer ${props.turn.seq}. See the calculation in Detail${where}`;
});

const CHIP =
  "min-h-7 cursor-pointer rounded-lg border bg-card px-2.5 text-xs break-all outline-none hover:border-primary hover:bg-accent focus-visible:ring-3 focus-visible:ring-ring/50";
const chip = (what: string): string[] => [
  CHIP,
  props.opened === what ? "border-primary bg-accent" : "border-border",
];

/** What the server cut for good: only the start of the text was kept. */
const kept = (name: "question" | "answer" | "thinking"): string | null =>
  cut(name) ? null : truncatedNote(texts.value[name]);

/** The line in the place of a question with no text; null when there is one. */
const unasked = computed(() =>
  questionReason(texts.value.question, props.storeText, props.retentionDays),
);

/** The button that selects an answer to annotate; in a sheet it also opens the panel. */
const annotatable = computed(
  () =>
    props.annotate &&
    props.context === null &&
    (!props.selected || props.sheet),
);

/** A click on a control or a selection of text in the answer is not a click on the answer. */
function clicked(event: MouseEvent): void {
  const inside =
    event.target instanceof Element &&
    event.target.closest("a, button, summary, details");
  if (!inside && window.getSelection()?.isCollapsed !== false) emit("select");
}
</script>

<template>
  <div
    class="flex flex-col gap-3"
    :data-turn="turn.turnRef"
    :data-trace="turn.traceId"
    data-testid="chat-turn"
  >
    <div
      class="max-w-[85%] self-end rounded-2xl rounded-br-sm bg-secondary px-3.5 py-2.5 text-[15px] break-words whitespace-pre-wrap sm:max-w-[70%]"
      data-testid="chat-question"
    >
      <span class="sr-only">Person, turn {{ turn.seq }}: </span>
      <template v-if="unasked === null">{{ texts.question.text }}</template>
      <span
        v-else
        class="text-muted-foreground italic"
        :data-testid="
          texts.question.state === 'not_found' ? 'turn-text-reason' : undefined
        "
        >{{ unasked }}</span
      >
      <p v-if="kept('question')" class="text-xs text-muted-foreground">
        {{ kept("question") }}
      </p>
      <CutText
        v-if="cut('question')"
        :loading="loading"
        :failed="query.isError.value"
        @whole="readWhole"
      />
      <OriginalLink
        v-if="turn.question.cleaned"
        class="mt-1 block whitespace-normal"
        what="original-question"
        :of="`question ${turn.seq}`"
        @open="emit('open', 'original-question')"
      />
    </div>

    <div
      :class="[
        '-ml-3.5 flex min-w-0 cursor-pointer flex-col gap-2 border-l-[3px] pl-3.5 text-[15px] leading-relaxed',
        selected ? 'border-primary' : 'border-transparent hover:border-border',
      ]"
      :aria-current="selected ? 'true' : undefined"
      data-testid="chat-answer"
      @click="clicked"
    >
      <span class="sr-only">Agent, turn {{ turn.seq }}: </span>
      <MarkdownText v-if="texts.answer.text" :text="texts.answer.text" />
      <p v-else class="text-muted-foreground italic">
        {{
          turn.status === "error"
            ? "This turn failed."
            : (reason(texts.answer) ??
              (texts.answer.state === "truncated"
                ? "No text was found in the part of the answer that was kept."
                : "The model answered with no text."))
        }}
      </p>
      <p v-if="kept('answer')" class="text-xs text-muted-foreground">
        {{ kept("answer") }}
      </p>
      <CutText
        v-if="cut('answer')"
        :loading="loading"
        :failed="query.isError.value"
        @whole="readWhole"
      />
      <OriginalLink
        v-if="turn.answer.cleaned"
        what="original-answer"
        :of="`answer ${turn.seq}`"
        @open="emit('open', 'original-answer')"
      />

      <details
        v-if="turn.thinking.state !== 'not_received'"
        class="text-[13px] text-muted-foreground"
        data-testid="chat-thinking"
      >
        <summary
          class="w-fit cursor-pointer rounded-sm font-medium outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
        >
          Thinking
        </summary>
        <p class="mt-1.5 border-l-2 border-border pl-3 whitespace-pre-wrap">
          {{ texts.thinking.text ?? reason(texts.thinking) }}
        </p>
        <p v-if="kept('thinking')" class="text-xs">
          {{ kept("thinking") }}
        </p>
        <CutText
          v-if="cut('thinking')"
          :loading="loading"
          :failed="query.isError.value"
          @whole="readWhole"
        />
        <OriginalLink
          v-if="turn.thinking.cleaned"
          class="mt-1"
          what="original-thinking"
          :of="`thinking ${turn.seq}`"
          @open="emit('open', 'original-thinking')"
        />
      </details>

      <div
        v-if="turn.chunks.length > 0"
        class="flex flex-wrap items-center gap-1.5"
      >
        <span class="text-xs text-muted-foreground">Retrieved</span>
        <button
          v-for="(c, i) in turn.chunks"
          :key="`${c.toolCallId}:${c.rank}`"
          type="button"
          :class="chip(`chunk-${i}`)"
          :data-chip="`chunk-${i}`"
          data-testid="chat-chunk"
          @click="emit('open', `chunk-${i}`)"
        >
          {{ c.sourceName }}
        </button>
        <span v-if="turn.chunksTruncated" class="text-xs text-muted-foreground"
          >and more in Detail</span
        >
      </div>
      <div
        v-if="turn.toolCalls.length > 0"
        class="flex flex-wrap items-center gap-1.5"
      >
        <span class="text-xs text-muted-foreground">Tools</span>
        <button
          v-for="(c, i) in turn.toolCalls"
          :key="c.toolCallId"
          type="button"
          :class="[
            chip(`tool-${i}`),
            c.status === 'error' && 'text-destructive',
          ]"
          :data-chip="`tool-${i}`"
          data-testid="chat-tool"
          @click="emit('open', `tool-${i}`)"
        >
          {{ c.name }}<template v-if="c.status === 'error'"> · failed</template>
        </button>
        <span
          v-if="turn.toolCallsTruncated"
          class="text-xs text-muted-foreground"
          >and more in Detail</span
        >
      </div>

      <div class="flex flex-wrap items-center gap-x-2 gap-y-1">
        <template v-if="like !== null">
          <Button
            variant="ghost"
            size="icon-sm"
            :class="like === true && 'bg-accent'"
            :aria-pressed="like === true"
            :aria-label="`Like answer ${turn.seq}`"
            :aria-disabled="frozen"
            data-testid="chat-like"
            @click="emit('like', true)"
          >
            <ThumbsUp :class="like === true && 'fill-current'" />
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            :class="like === false && 'bg-accent'"
            :aria-pressed="like === false"
            :aria-label="`Dislike answer ${turn.seq}`"
            :aria-disabled="frozen"
            data-testid="chat-dislike"
            @click="emit('like', false)"
          >
            <ThumbsDown :class="like === false && 'fill-current'" />
          </Button>
        </template>
        <span
          v-if="context !== null"
          class="text-xs text-muted-foreground"
          data-testid="chat-context"
          >{{ context }}</span
        >
        <span
          v-else-if="selected && annotate"
          class="text-xs font-medium text-primary"
          >Annotating this answer</span
        >
        <Button
          v-if="annotatable"
          variant="ghost"
          size="sm"
          class="text-xs"
          :aria-label="`Annotate: answer ${turn.seq}`"
          data-testid="chat-select"
          @click="emit('select')"
          >Annotate</Button
        >
        <Button
          v-if="readerButton && sheet && !annotate"
          variant="ghost"
          size="sm"
          class="text-xs text-muted-foreground"
          :aria-label="`More about this answer: answer ${turn.seq}`"
          data-testid="chat-about-answer"
          @click="emit('select')"
          >More about this answer</Button
        >
        <span
          role="status"
          :class="[
            'text-xs',
            quick?.failed ? 'text-destructive' : 'text-success',
            !quick?.message && 'sr-only',
          ]"
          data-testid="chat-like-status"
          >{{ quick?.message }}</span
        >
        <Button
          v-if="quick?.undo && !quick.busy"
          variant="link"
          size="sm"
          class="h-auto p-0 text-xs"
          :aria-label="`Undo on answer ${turn.seq}`"
          data-testid="chat-like-undo"
          @click="emit('undo')"
          >Undo</Button
        >
        <RouterLink
          v-if="turn.cost && costLabel !== null"
          :to="costTo"
          :target="newTab ? '_blank' : undefined"
          :aria-label="costLabel"
          class="inline-flex items-center gap-1 rounded-sm px-1 text-xs text-muted-foreground tabular-nums outline-none hover:text-foreground hover:underline focus-visible:ring-3 focus-visible:ring-ring/50"
          data-testid="chat-cost"
          ><CostAmount :cost="turn.cost" /><ExternalLink
            v-if="newTab"
            class="size-3 shrink-0"
            aria-hidden="true"
        /></RouterLink>
        <span
          v-if="unsaved"
          class="text-xs text-warning"
          data-testid="chat-unsaved"
          >Not saved yet</span
        >
        <span
          v-if="own.length > 0"
          class="text-xs break-words text-muted-foreground"
          data-testid="chat-own-scores"
          >You: {{ own.join(", ") }}</span
        >
      </div>
    </div>
  </div>
</template>
