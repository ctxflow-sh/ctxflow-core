<script setup lang="ts">
/**
 * The scores of one trace or one conversation, read only: one group per field (and per scored span or document) with its track,
 * and one row per current score with its value, author, comment and time. A corrected score keeps its
 * earlier values under it.
 */
import { useInfiniteQuery, useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import ScoreLegend from "@/components/scores/ScoreLegend.vue";
import ScoreMark from "@/components/scores/ScoreMark.vue";
import ScoreTrack from "@/components/scores/ScoreTrack.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDateTime } from "@/lib/format";
import {
  SOURCE_LABELS,
  VALUE_TYPE_LABELS,
  scoreAuthor,
  scorePosition,
  scoreValueText,
} from "@/lib/scores";
import {
  getTraceOptions,
  listScoresInfiniteQueryKey,
} from "@/generated/api/@tanstack/vue-query.gen";
import { listScores } from "@/generated/api/sdk.gen";
import type { EvalsScorePageBody, ScoreBody } from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  /** The trace whose scores are read; not with `conversationRef`. */
  traceId?: string;
  conversationRef?: string;
  /** The trace as `getTrace` names it, to name the spans that are scored. */
  traceRef?: string;
}>();

const query = useInfiniteQuery(
  computed(() => {
    const path = {
      projectId: props.projectId,
      environmentId: props.environmentId,
    };
    const input = {
      ...(props.traceId === undefined ? {} : { traceId: props.traceId }),
      ...(props.conversationRef === undefined
        ? {}
        : { conversationRef: props.conversationRef }),
      includeHistory: true,
      limit: 100,
    };
    return {
      queryKey: listScoresInfiniteQueryKey({ path, query: input }),
      queryFn: async ({
        pageParam,
        signal,
      }: {
        pageParam: string | undefined;
        signal: AbortSignal;
      }) =>
        (
          await listScores({
            path,
            query: {
              ...input,
              ...(pageParam === undefined ? {} : { cursor: pageParam }),
            },
            signal,
            throwOnError: true,
          })
        ).data,
      initialPageParam: undefined as string | undefined,
      getNextPageParam: (last: EvalsScorePageBody) =>
        last.nextCursor ?? undefined,
    };
  }),
);
const rows = computed(
  () => query.data.value?.pages.flatMap((p) => p.items) ?? [],
);

/** What makes a score the same one over time: a correction replaces the row with these. */
const identity = (s: ScoreBody): string =>
  JSON.stringify([s.fieldId, s.spanId, s.itemRef, s.source, s.author]);

interface Row {
  score: ScoreBody;
  history: ScoreBody[];
}
const groups = computed(() => {
  const history = new Map<string, ScoreBody[]>();
  for (const s of rows.value.filter((r) => r.supersededAt !== null)) {
    const key = identity(s);
    history.set(key, [...(history.get(key) ?? []), s]);
  }
  const byTarget = new Map<string, Row[]>();
  for (const score of rows.value.filter((r) => r.supersededAt === null)) {
    const key = JSON.stringify([score.fieldId, score.spanId, score.itemRef]);
    byTarget.set(key, [
      ...(byTarget.get(key) ?? []),
      { score, history: history.get(identity(score)) ?? [] },
    ]);
  }
  return [...byTarget].flatMap(([key, list]) => {
    const [head] = list;
    if (head === undefined) return [];
    const marks = list.flatMap(({ score }) => {
      const position = scorePosition(score);
      return position === null
        ? []
        : [
            {
              id: score.id,
              source: score.source,
              position,
              label: `${SOURCE_LABELS[score.source]} ${scoreValueText(score)}`,
            },
          ];
    });
    return [{ key, head: head.score, rows: list, marks }];
  });
});
const spans = useQuery(
  computed(() => ({
    ...getTraceOptions({
      path: {
        environmentId: props.environmentId,
        traceRef: props.traceRef ?? "",
      },
    }),
    enabled: rows.value.some((r) => r.spanId !== null),
  })),
);
/** A span by its name, when the trace has it, and the start of its id. */
function spanLabel(spanId: string): string {
  const name = spans.data.value?.spans.find((s) => s.spanId === spanId)?.name;
  return name === undefined ? spanId : `${name} (${spanId.slice(0, 8)})`;
}
function targetNote(score: ScoreBody): string | null {
  if (score.spanId === null) return null;
  const span = spanLabel(score.spanId);
  return score.itemRef === null
    ? `On span ${span}`
    : `On document ${score.itemRef} of span ${span}`;
}
</script>

<template>
  <div class="@container flex min-w-0 flex-col" data-testid="turn-scores">
    <div
      v-if="query.isPending.value"
      class="flex flex-col gap-2 py-3"
      aria-busy="true"
      data-testid="scores-loading"
    >
      <span class="sr-only">Loading the scores…</span>
      <Skeleton class="h-10 w-full" />
      <Skeleton class="h-10 w-full" />
    </div>
    <ViewError
      v-else-if="query.isError.value && rows.length === 0"
      class="my-3"
      what="the scores"
      @retry="void query.refetch()"
    />
    <PanelEmpty
      v-else-if="groups.length === 0 && !query.hasNextPage.value"
      class="mx-0"
      data-testid="scores-empty"
    >
      No scores yet.
    </PanelEmpty>
    <template v-else>
      <ul class="divide-y divide-border border-b border-border">
        <li
          v-for="g in groups"
          :key="g.key"
          class="grid gap-x-4 gap-y-1.5 py-2.5 @xl:grid-cols-[minmax(0,10rem)_10rem_minmax(0,1fr)]"
        >
          <div class="min-w-0">
            <p class="text-sm font-medium break-words">{{ g.head.field }}</p>
            <p class="text-xs text-muted-foreground">
              {{ VALUE_TYPE_LABELS[g.head.valueType] }}
            </p>
            <p
              v-if="targetNote(g.head)"
              class="text-xs break-all text-muted-foreground"
              data-testid="score-target"
            >
              {{ targetNote(g.head) }}
            </p>
          </div>
          <div class="max-w-48 @xl:max-w-none">
            <ScoreTrack v-if="g.marks.length > 0" :marks="g.marks" />
          </div>
          <ul class="flex min-w-0 flex-col gap-2">
            <li
              v-for="{ score, history } in g.rows"
              :key="score.id"
              class="min-w-0 text-sm"
              :data-source="score.source"
              :data-field="score.field"
              data-testid="score-row"
            >
              <div class="flex flex-wrap items-baseline gap-x-3">
                <span
                  :class="[
                    'min-w-12 font-medium break-words tabular-nums',
                    score.valueType === 'text' && 'whitespace-pre-wrap',
                    score.textExpired &&
                      score.valueType === 'text' &&
                      'text-muted-foreground',
                  ]"
                  data-testid="score-value"
                  >{{ scoreValueText(score) }}</span
                >
                <span
                  class="inline-flex items-center gap-1.5"
                  data-testid="score-author"
                  ><ScoreMark :source="score.source" />{{
                    scoreAuthor(score)
                  }}</span
                >
                <time
                  :datetime="score.createdAt"
                  class="text-xs text-muted-foreground"
                  >{{ formatDateTime(score.createdAt) }}</time
                >
              </div>
              <p
                v-if="score.comment"
                class="break-words whitespace-pre-wrap text-muted-foreground"
                data-testid="score-comment"
              >
                {{ score.comment }}
              </p>
              <p
                v-else-if="score.textExpired && score.valueType !== 'text'"
                class="text-muted-foreground"
                data-testid="score-comment-expired"
              >
                Comment expired.
              </p>
              <details v-if="history.length > 0" data-testid="score-history">
                <summary
                  class="w-fit cursor-pointer rounded-sm text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-3 focus-visible:ring-ring/50"
                  data-testid="score-history-toggle"
                >
                  {{
                    history.length === 1
                      ? "1 earlier value"
                      : `${history.length} earlier values`
                  }}
                </summary>
                <ul
                  class="mt-1 flex flex-col gap-1 border-l border-border pl-3 text-muted-foreground"
                >
                  <li
                    v-for="old in history"
                    :key="old.id"
                    class="break-words"
                    data-testid="score-history-row"
                  >
                    <span class="font-medium tabular-nums">{{
                      scoreValueText(old)
                    }}</span>
                    <span v-if="old.comment"> · {{ old.comment }}</span>
                    <span class="text-xs">
                      · {{ formatDateTime(old.createdAt) }}</span
                    >
                  </li>
                </ul>
              </details>
            </li>
          </ul>
        </li>
      </ul>
      <div
        v-if="query.hasNextPage.value"
        class="flex flex-wrap items-center gap-3 py-2 text-sm text-muted-foreground"
        data-testid="scores-cut"
      >
        <span>The list is cut: there are more scores.</span>
        <Button
          size="sm"
          variant="outline"
          :disabled="query.isFetchingNextPage.value"
          data-testid="scores-more"
          @click="void query.fetchNextPage()"
          >Load more</Button
        >
      </div>
      <ScoreLegend class="py-2" />
    </template>
  </div>
</template>
