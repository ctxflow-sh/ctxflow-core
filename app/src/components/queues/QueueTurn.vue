<script setup lang="ts">
/** The turn under review: question, answer, and what the calls of the turn gave the model. No score is read. */
import { computed } from "vue";
import ViewError from "@/components/views/ViewError.vue";
import { Skeleton } from "@/components/ui/skeleton";
import { useTraceTurn } from "@/composables/useTraceTurns";
import { textReason, truncatedNote } from "@/lib/turn-text";
import type { AnalyticsTextValue } from "@/generated/api/types.gen";

const props = defineProps<{ environmentId: string; traceId: string }>();

const turn = useTraceTurn(props.environmentId, () => props.traceId);
const text = computed(() => turn.data.value?.text ?? null);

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
  return t.toolCalls.map((call) => ({
    id: call.toolCallId,
    name: turn.data.value?.names.get(call.toolCallId) ?? "Call",
    blocks:
      call.items.length > 0
        ? call.items.map((item, i) =>
            block(`item-${item.rank}`, `Item ${i + 1}`, item.content, t),
          )
        : [
            block("input", "Input", call.input, t),
            block("output", "Output", call.output, t),
          ],
  }));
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
      v-else-if="turn.isError.value"
      class="m-3.5"
      what="the turn"
      @retry="void turn.refetch()"
    />
    <p
      v-else-if="text === null"
      class="p-3.5 text-sm text-muted-foreground"
      data-testid="queue-turn-missing"
    >
      The text of this turn cannot be read here: its spans are gone or are not a
      turn. Skip it if you cannot judge it.
    </p>
    <template v-else>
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
        <h3 class="font-medium break-words">{{ call.name }}</h3>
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
