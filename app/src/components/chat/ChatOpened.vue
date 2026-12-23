<script setup lang="ts">
/** A chunk, a tool call or a stored text of an answer, shown in the side panel in place of the annotation. */
import { computed, onMounted, ref } from "vue";
import ChatLinks from "@/components/chat/ChatLinks.vue";
import CutText from "@/components/chat/CutText.vue";
import OpenedOriginal from "@/components/chat/OpenedOriginal.vue";
import { Button } from "@/components/ui/button";
import { useWholeText } from "@/composables/useWholeText";
import { chunkLinks, toolLinks, type ChatLinkContext } from "@/lib/chat-links";
import { textReason, truncatedNote } from "@/lib/turn-text";
import type {
  AnalyticsChatTurn,
  AnalyticsTextValue,
} from "@/generated/api/types.gen";

const props = defineProps<{
  turn: AnalyticsChatTurn;
  /** `chunk-<i>`, `tool-<i>` or `original-<text>`. */
  what: string;
  /** The person's role can annotate: what "Back" leads to is called so. */
  annotate: boolean;
  storeText: boolean;
  retentionDays: number;
  links: ChatLinkContext;
  newTab: boolean;
}>();
defineEmits<{ back: [] }>();

const index = computed(() =>
  Number(props.what.slice(props.what.indexOf("-") + 1)),
);
const chunk = computed(() =>
  props.what.startsWith("chunk-") ? props.turn.chunks[index.value] : undefined,
);
const originalText = computed(() =>
  (["question", "answer", "thinking"] as const).find(
    (name) => props.what === `original-${name}`,
  ),
);
const tool = computed(() =>
  props.what.startsWith("tool-")
    ? props.turn.toolCalls[index.value]
    : undefined,
);
/** Where a chunk stands among those its retrieval gave. */
const position = computed(() => {
  const picked = chunk.value;
  if (picked === undefined) return "";
  const same = props.turn.chunks.filter(
    (c) => c.toolCallId === picked.toolCallId,
  );
  return `${same.indexOf(picked) + 1} of ${same.length}`;
});

const related = computed(() => {
  if (chunk.value !== undefined)
    return chunkLinks(props.links, props.turn, chunk.value);
  return tool.value === undefined
    ? []
    : toolLinks(props.links, props.turn, tool.value);
});

const { asked, query, whole } = useWholeText(() => props.turn.turnRef);
/** The tool texts as they are stored, read when a person asks for one that was cleaned. */
const stored = useWholeText(() => props.turn.turnRef, true, true);
/** The parts of the tool call whose stored value is shown. */
const original = ref<string[]>([]);
function showOriginal(key: string): void {
  stored.asked.value = true;
  original.value = [...original.value, key];
}
const loading = computed(() => asked.value && query.isFetching.value);
function readWhole(): void {
  if (asked.value) void query.refetch();
  else asked.value = true;
}
/** The whole texts of one call, once read. */
const wholeCall = (id: string) =>
  whole.value?.toolCalls.find((c) => c.toolCallId === id);

const shown = (text: AnalyticsTextValue): string =>
  text.text ??
  textReason(text, props.storeText, props.retentionDays) ??
  "No text";

const chunkText = computed(() => {
  const picked = chunk.value;
  if (picked === undefined) return undefined;
  const item = wholeCall(picked.toolCallId)?.items.find(
    (i) => i.rank === picked.rank,
  );
  return {
    value: item?.content ?? picked.text,
    cut: picked.text.cut && item === undefined,
  };
});

const parts = computed(() => {
  const call = tool.value;
  if (call === undefined) return [];
  const full = wholeCall(call.toolCallId);
  const first = stored.whole.value?.toolCalls.find(
    (c) => c.toolCallId === call.toolCallId,
  );
  return (
    [
      { key: "input", label: "Input" },
      { key: "output", label: "Result" },
      { key: "error", label: "Error" },
    ] as const
  )
    .filter((p) => p.key !== "error" || call.status === "error")
    .map((p) => {
      const asStored = original.value.includes(p.key);
      return {
        key: p.key,
        label: p.label,
        value: asStored
          ? (first?.[p.key] ?? call[p.key])
          : (full?.[p.key] ?? call[p.key]),
        cut: !asStored && call[p.key].cut && full === undefined,
        cleaned: call[p.key].cleaned && !asStored,
        asStored,
        loading: asStored && first === undefined && !stored.query.isError.value,
      };
    });
});

const back = ref<InstanceType<typeof Button> | null>(null);
onMounted(() => {
  const el: unknown = back.value?.$el;
  if (el instanceof HTMLElement) el.focus();
});
</script>

<template>
  <div class="flex min-w-0 flex-col gap-3" data-testid="chat-opened">
    <Button
      ref="back"
      variant="outline"
      size="sm"
      class="w-fit"
      data-testid="chat-back"
      @click="$emit('back')"
      >Back to {{ annotate ? "annotation" : "scores" }}</Button
    >
    <OpenedOriginal
      v-if="originalText"
      :turn-ref="turn.turnRef"
      :name="originalText"
      :store-text="storeText"
      :retention-days="retentionDays"
    />
    <template v-else-if="chunk && chunkText">
      <p class="text-xs text-muted-foreground">Retrieved chunk</p>
      <h2 class="text-sm font-semibold break-all">{{ chunk.sourceName }}</h2>
      <p class="text-sm break-words whitespace-pre-wrap">
        {{ shown(chunkText.value) }}
      </p>
      <p
        v-if="!chunkText.cut && truncatedNote(chunkText.value)"
        class="text-xs text-muted-foreground"
      >
        {{ truncatedNote(chunkText.value) }}
      </p>
      <CutText
        v-if="chunkText.cut"
        :loading="loading"
        :failed="query.isError.value"
        @whole="readWhole"
      />
      <dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-[13px]">
        <dt class="text-muted-foreground">Position</dt>
        <dd>{{ position }}</dd>
        <template v-if="chunk.score !== null">
          <dt class="text-muted-foreground">Similarity</dt>
          <dd class="tabular-nums">{{ chunk.score.toFixed(2) }}</dd>
        </template>
      </dl>
      <ChatLinks :links="related" :new-tab="newTab" :blind="links.blind" />
    </template>
    <template v-else-if="tool">
      <p class="text-xs text-muted-foreground">Tool call</p>
      <h2 class="text-sm font-semibold break-all">{{ tool.name }}</h2>
      <ChatLinks :links="related" :new-tab="newTab" :blind="links.blind" />
      <template v-for="p in parts" :key="p.label">
        <h3 class="text-xs font-medium text-muted-foreground">{{ p.label }}</h3>
        <pre
          v-if="!p.loading"
          class="max-h-72 overflow-auto rounded-md border border-border bg-background p-2.5 font-mono text-xs break-words whitespace-pre-wrap"
          tabindex="0"
          >{{ shown(p.value) }}</pre>
        <p
          v-if="!p.loading && !p.cut && truncatedNote(p.value)"
          class="text-xs text-muted-foreground"
        >
          {{ truncatedNote(p.value) }}
        </p>
        <CutText
          v-if="p.cut"
          :loading="loading"
          :failed="query.isError.value"
          @whole="readWhole"
        />
        <Button
          v-if="p.cleaned"
          variant="link"
          size="sm"
          class="h-auto min-h-7 w-fit self-start p-0 text-xs font-normal text-muted-foreground max-md:min-h-9"
          :aria-label="`Show original: ${p.label.toLowerCase()} of ${tool.name}`"
          data-testid="chat-tool-original"
          @click="showOriginal(p.key)"
          >Show original</Button
        >
        <p
          v-else-if="p.asStored"
          aria-live="polite"
          class="text-xs text-muted-foreground"
          :data-testid="`chat-tool-original-${p.key}`"
        >
          {{
            stored.query.isError.value
              ? "Could not load the original."
              : p.loading
                ? "Loading the original."
                : "Original, as it is stored."
          }}
        </p>
      </template>
    </template>
  </div>
</template>
