<script setup lang="ts">
/**
 * The page when its range has no score: with older scores, a short text with a way to the range that holds the
 * newest one; with none in the last year, how to get the first one.
 */
import { useQuery } from "@tanstack/vue-query";
import { computed } from "vue";
import ScoresEmpty from "@/components/scores/ScoresEmpty.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDate } from "@/lib/format";
import { listScoresOptions } from "@/generated/api/@tanstack/vue-query.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  /** The range in words, e.g. "the last 30 days". */
  range: string;
}>();
const emit = defineEmits<{
  /** A range of whole days, `YYYY-MM-DD` both, that holds the newest score. */
  show: [from: string, to: string];
}>();

const DAY_MS = 86_400_000;
/** The newest score of the last year (a list reads at most 366 days). */
const newest = useQuery(
  listScoresOptions({
    path: {
      projectId: props.projectId,
      environmentId: props.environmentId,
    },
    query: {
      from: new Date(Date.now() - 365 * DAY_MS).toISOString(),
      limit: 1,
    },
  }),
);
const latest = computed(() => newest.data.value?.items[0]?.createdAt);

/** The `YYYY-MM-DD` of an instant in the viewer's zone. */
const dayOf = (at: number): string => new Date(at).toLocaleDateString("en-CA");

/** The widest range the figures cover, ending on the day of the newest score. */
function show(createdAt: string): void {
  const at = Date.parse(createdAt);
  emit("show", dayOf(at - 28 * DAY_MS), dayOf(at));
}
</script>

<template>
  <ViewError
    v-if="newest.isError.value"
    class="m-4"
    what="the scores"
    @retry="newest.refetch()"
  />
  <div
    v-else-if="newest.data.value === undefined"
    class="p-4"
    data-testid="evals-loading"
  >
    <Skeleton class="h-10 w-full" />
  </div>
  <div
    v-else-if="latest !== undefined"
    class="flex flex-col items-start gap-3 px-4 py-8 sm:px-6"
    data-testid="evals-out-of-range"
  >
    <h2 class="text-xl font-semibold">No scores in {{ range }}</h2>
    <p class="text-muted-foreground">
      The newest score is from {{ formatDate(latest) }}.
    </p>
    <Button
      variant="outline"
      size="sm"
      data-testid="evals-show-range"
      @click="show(latest)"
      >Show the days up to it</Button
    >
  </div>
  <ScoresEmpty v-else v-bind="props" />
</template>
