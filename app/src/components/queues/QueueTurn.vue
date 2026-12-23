<script setup lang="ts">
/** The turn under review: question, answer, and what the calls of the turn gave the model. No score is read. */
import { computed, watch } from "vue";
import ViewError from "@/components/views/ViewError.vue";
import { Skeleton } from "@/components/ui/skeleton";
import { useTraceTurn } from "@/composables/useTraceTurns";
import { textReason, truncatedNote } from "@/lib/turn-text";
import type { AnalyticsTextValue } from "@/generated/api/types.gen";

const props = defineProps<{ environmentId: string; traceId: string }>();

const emit = defineEmits<{
  /** The turn on screen; null while there is none. */
  shown: [turn: { traceId: string; ref: string; question: string } | null];
}>();

const turn = useTraceTurn(props.environmentId, () => props.traceId);
const text = computed(() => turn.data.value?.text ?? null);

watch(
  () => turn.data.value,
  (data) => {
    const ref = data?.ref ?? null;
    emit(
      "shown",
      ref === null
        ? null
        : {
            traceId: props.traceId,
            ref,
            question: data?.text?.prompt.text ?? "",
          },
    );
  },
  { immediate: true },
);
/** Why there is no turn to show. */
const missing = computed(() => {
  const data = turn.data.value;
  if (data === undefined) return "";
  if (data.spans.size === 0)
    return "No span of this trace can be read: they were deleted or are older than a year.";
  return `The turn of this trace was not found: ${data.tried} of its spans were tried and none is a turn.`;
});

/** Names the turn shown among the several of its trace: its span and when it started. */
const which = computed(() => {
  const data = turn.data.value;
  const span = data?.spans.get(data.ref?.split("-")[1] ?? "");
  if (span === undefined) return "not the others";
  if (span.startedAt === null) return `the one of “${span.name}”`;
  const at = new Date(span.startedAt).toLocaleTimeString("en-GB");
  return `the one of “${span.name}” started at ${at}`;
});

interface Block {
  key: string;
  label: string;
  body: string;
  missing: boolean;
  note: string | null;
}
function block(
  key: string,
  label: string,
  value: AnalyticsTextValue,
  settings: { storeText: boolean; retentionDays: number },
): Block {
  const reason = textReason(value, settings.storeText, settings.retentionDays);
  return {
    key,
    label,
    body: reason ?? value.text ?? "",
    missing: reason !== null,
    note: truncatedNote(value),
  };
}
const exchange = computed(() => {
  const t = text.value;
  if (t === null) return [];
  return [
    block("queue-turn-question", "Question", t.prompt, t),
    block("queue-turn-answer", "Answer", t.answer, t),
  ];
});
const context = computed(() => {
  const t = text.value;
  if (t === null) return [];
  return t.toolCalls.map((call) => {
    const span = turn.data.value?.spans.get(call.toolCallId);
    const failed = span?.status === "error";
    const error = failed || call.error.state !== "not_received";
    // A failed call with no output says its error alone.
    const silent = error && call.output.state === "not_received";
    let results: Block[] = silent
      ? []
      : [block("output", "Output", call.output, t)];
    if (call.items.length > 0)
      results = call.items.map((item, i) =>
        block(`item-${item.rank}`, `Item ${i + 1}`, item.content, t),
      );
    return {
      id: call.toolCallId,
      name: span?.name ?? "Call",
      failed,
      blocks: [
        block("input", "Input", call.input, t),
        ...results,
        ...(error ? [block("error", "Error", call.error, t)] : []),
      ],
    };
  });
});
</script>

<template>
  <section
    class="flex min-w-0 flex-col"
    aria-label="Turn"
    data-testid="queue-turn"
  >
    <div
      v-if="turn.isPending.value"
      class="flex flex-col gap-2 p-3.5"
      aria-busy="true"
    >
      <span class="sr-only">Loading the turn…</span>
      <Skeleton class="h-6 w-3/4" />
      <Skeleton class="h-20 w-full" />
    </div>
    <ViewError
      v-else-if="turn.isError.value && !turn.data.value"
      class="m-3.5"
      what="the turn"
      @retry="void turn.refetch()"
    />
    <p
      v-else-if="text === null"
      class="p-3.5 text-sm text-muted-foreground"
      data-testid="queue-turn-missing"
    >
      {{ missing }} Skip it: a turn that is not shown cannot be saved.
    </p>
    <template v-else>
      <p
        v-if="turn.data.value?.further !== 'no'"
        class="border-b border-border px-3.5 py-2 text-sm text-warning"
        data-testid="queue-turn-further"
      >
        {{
          turn.data.value?.further === "yes"
            ? `This trace has more than one turn. Only one is shown here, ${which}`
            : "This trace may have more turns than the one shown here"
        }}, and your score is for the complete trace.
      </p>
      <dl
        class="grid min-w-0 gap-x-3 gap-y-1.5 p-3.5 text-sm sm:grid-cols-[5rem_minmax(0,72ch)]"
      >
        <template v-for="b in exchange" :key="b.key">
          <dt class="text-[13px] text-muted-foreground">{{ b.label }}</dt>
          <dd class="min-w-0" :data-testid="b.key">
            <p
              :class="[
                'break-words whitespace-pre-wrap',
                b.missing && 'text-muted-foreground italic',
              ]"
            >
              {{ b.body }}
            </p>
            <p v-if="b.note" class="text-xs text-muted-foreground">
              {{ b.note }}
            </p>
          </dd>
        </template>
      </dl>
      <p
        v-if="context.length === 0"
        class="border-t border-border px-3.5 py-2.5 text-sm text-muted-foreground"
        data-testid="queue-turn-no-context"
      >
        This turn has no retrieval or tool call.
      </p>
      <div
        v-for="call in context"
        :key="call.id"
        class="border-t border-border px-3.5 py-2.5 text-sm"
        data-testid="queue-turn-context"
      >
        <h3 class="font-medium break-words">
          {{ call.name
          }}<span v-if="call.failed" class="text-destructive"> · failed</span>
        </h3>
        <div v-for="b in call.blocks" :key="b.key" class="mt-1.5 max-w-[72ch]">
          <p class="text-xs text-muted-foreground">
            {{ b.label }}<template v-if="b.note"> · {{ b.note }}</template>
          </p>
          <p
            :class="[
              'max-h-48 overflow-auto break-words whitespace-pre-wrap',
              b.missing && 'text-muted-foreground italic',
            ]"
            tabindex="0"
          >
            {{ b.body }}
          </p>
        </div>
      </div>
      <p
        v-if="text.toolCallsTruncated"
        class="px-3.5 pb-2 text-xs text-muted-foreground"
      >
        More calls are not shown.
      </p>
    </template>
  </section>
</template>
