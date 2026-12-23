<script setup lang="ts">
/**
 * The scores of one field in the window, newest first: value, who gave it and a link to its turn. The source and
 * the range of values are filtered in the URL, with the same parameters as the score filter of the lists.
 */
import { keepPreviousData, useQuery } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import PaginationBar from "@/components/views/PaginationBar.vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import SelectField from "@/components/views/SelectField.vue";
import ViewError from "@/components/views/ViewError.vue";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { useQueryParam } from "@/composables/useQueryParam";
import { useUrlCursor } from "@/composables/useUrlCursor";
import { formatDateTime } from "@/lib/format";
import {
  SCORE_FILTER_KEYS,
  SCORE_SOURCES,
  SOURCE_LABELS,
  parseScoreFilter,
  scoreAuthor,
  scoreFilterParams,
  scoreFilterQuery,
  scoreValueText,
  type ScoreFilterValue,
} from "@/lib/scores";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import { listScoresOptions } from "@/generated/api/@tanstack/vue-query.gen";
import type { EvalsFieldBody } from "@/generated/api/types.gen";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  field: EvalsFieldBody;
  /** The window of the page, ISO 8601. */
  range: { from: string; to: string };
}>();

const route = useRoute();
const router = useRouter();
const param = useQueryParam();
const pathOf = useEnvPathOf();
const pager = useUrlCursor("cursor");

const filter = computed<ScoreFilterValue>(() => ({
  ...(parseScoreFilter(param) ?? { source: null, min: null, max: null }),
  fieldId: props.field.id,
}));

const query = useQuery(
  computed(() => {
    const { scoreFieldId, scoreSource, scoreMin, scoreMax } = scoreFilterParams(
      filter.value,
    );
    const cursor = pager.cursor.value;
    return {
      ...listScoresOptions({
        path: {
          projectId: props.projectId,
          environmentId: props.environmentId,
        },
        query: {
          fieldId: scoreFieldId,
          ...(scoreSource === undefined ? {} : { source: scoreSource }),
          ...(scoreMin === undefined ? {} : { minValue: scoreMin }),
          ...(scoreMax === undefined ? {} : { maxValue: scoreMax }),
          // A cursor carries the window it was made with.
          ...(cursor === undefined ? props.range : { cursor }),
          limit: 50,
        },
      }),
      placeholderData: keepPreviousData,
    };
  }),
);
const rows = computed(() => query.data.value?.items ?? []);

/** Writes the filter in the URL; the list starts again at its newest page. */
function apply(next: Partial<ScoreFilterValue>): void {
  const drop: readonly string[] = [...SCORE_FILTER_KEYS, ...pager.params];
  const rest = Object.fromEntries(
    Object.entries(route.query).filter(([key]) => !drop.includes(key)),
  );
  void router.push({
    query: { ...rest, ...scoreFilterQuery({ ...filter.value, ...next }) },
  });
}

const sourceOptions = [
  { value: "", label: "Any" },
  ...SCORE_SOURCES.map((s) => ({ value: s, label: SOURCE_LABELS[s] })),
];
const source = computed({
  get: () => filter.value.source ?? "",
  set: (v: string) =>
    apply({ source: SCORE_SOURCES.find((s) => s === v) ?? null }),
});

const likeOptions = [
  { value: "", label: "Any" },
  { value: "1", label: "Like" },
  { value: "0", label: "Dislike" },
];
const like = computed({
  get: () => {
    const { min, max } = filter.value;
    return min !== null && min === max ? String(min) : "";
  },
  set: (v: string) => {
    const value = v === "" ? null : Number(v);
    apply({ min: value, max: value });
  },
});

/** The bounds as typed; they apply on change (Enter or leaving the box). */
const from = ref("");
const to = ref("");
watch(
  () => [filter.value.min, filter.value.max],
  ([min, max]) => {
    from.value = min?.toString() ?? "";
    to.value = max?.toString() ?? "";
  },
  { immediate: true },
);
/** A bound as typed: null when empty; undefined when it is not a number from 0 to 1. */
function bound(text: string | number): number | null | undefined {
  const t = String(text).trim();
  if (t === "") return null;
  const n = Number(t);
  return n >= 0 && n <= 1 ? n : undefined;
}
const invalid = computed(() => {
  const min = bound(from.value);
  const max = bound(to.value);
  if (min === undefined || max === undefined) return true;
  return min !== null && max !== null && min > max;
});
function applyBounds(): void {
  const min = bound(from.value);
  const max = bound(to.value);
  if (invalid.value || min === undefined || max === undefined) return;
  if (min !== filter.value.min || max !== filter.value.max) apply({ min, max });
}

/** The conversations that hold these scores, over the same range. */
const conversations = computed(() => {
  const { range, from: since, to: until } = route.query;
  return {
    path: pathOf("conversations"),
    query: {
      ...(range === undefined ? {} : { range }),
      ...(since === undefined ? {} : { from: since }),
      ...(until === undefined ? {} : { to: until }),
      ...scoreFilterQuery(filter.value),
    },
  };
});

/** The turn of a trace: the server sends a trace id URL on to the turn (a full page load). */
const turnHref = (traceId: string): string =>
  `${pathOf("turns")}/${encodeURIComponent(traceId)}?panel=scores`;

const heading = ref<HTMLElement | null>(null);
defineExpose({ focus: () => heading.value?.focus() });
</script>

<template>
  <section
    class="border-t border-border"
    :aria-label="`Scores of ${field.name}`"
    data-testid="evals-field-scores"
    :data-field="field.name"
  >
    <div
      class="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-border px-4 py-2"
    >
      <h2
        ref="heading"
        tabindex="-1"
        class="rounded-sm text-sm font-semibold outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
      >
        {{ field.name }}
      </h2>
      <SelectField
        v-model="source"
        :options="sourceOptions"
        label="Source"
        testid="evals-filter-source"
      />
      <SelectField
        v-if="field.valueType === 'like'"
        v-model="like"
        :options="likeOptions"
        label="Value"
        testid="evals-filter-like"
      />
      <div
        v-else-if="field.valueType === 'number'"
        class="flex items-center gap-1.5"
      >
        <Label for="evals-min" class="text-xs font-normal text-muted-foreground"
          >From</Label
        >
        <Input
          id="evals-min"
          v-model="from"
          inputmode="decimal"
          placeholder="0"
          class="h-8 w-16 text-[13px]"
          :aria-invalid="invalid"
          data-testid="evals-filter-min"
          @change="applyBounds"
        />
        <Label for="evals-max" class="text-xs font-normal text-muted-foreground"
          >to</Label
        >
        <Input
          id="evals-max"
          v-model="to"
          inputmode="decimal"
          placeholder="1"
          class="h-8 w-16 text-[13px]"
          :aria-invalid="invalid"
          data-testid="evals-filter-max"
          @change="applyBounds"
        />
      </div>
      <p v-if="invalid" role="alert" class="text-xs text-destructive">
        Give numbers from 0 to 1, the first not above the second.
      </p>
      <RouterLink
        :to="conversations"
        class="ml-auto text-sm text-primary underline-offset-4 hover:underline"
        data-testid="evals-open-conversations"
        >Open in Conversations</RouterLink
      >
    </div>

    <ViewError
      v-if="query.isError.value"
      class="m-4"
      what="the scores"
      @retry="query.refetch()"
    />
    <div
      v-else-if="query.data.value === undefined"
      class="flex flex-col gap-2 p-4"
      data-testid="evals-field-loading"
    >
      <Skeleton class="h-8 w-full" />
      <Skeleton class="h-8 w-full" />
    </div>
    <PanelEmpty v-else-if="rows.length === 0" data-testid="evals-field-empty">
      No scores of this field match in this range.
    </PanelEmpty>
    <template v-else>
      <Table :class="CARD_TABLE" :aria-busy="query.isFetching.value">
        <TableHeader :class="CARD_HEAD">
          <TableRow>
            <TableHead>Turn</TableHead>
            <TableHead>Value</TableHead>
            <TableHead>From</TableHead>
            <TableHead>Scored</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody :class="CARD_BODY">
          <TableRow
            v-for="s in rows"
            :key="s.id"
            :class="CARD_ROW"
            class="align-top"
            data-testid="evals-score-item"
            :data-source="s.source"
          >
            <TableCell :class="CARD_CELL">
              <a
                :href="turnHref(s.traceId)"
                class="rounded-sm font-mono text-[13px] text-primary underline-offset-4 outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
                :aria-label="`Open the turn of trace ${s.traceId}`"
                data-testid="evals-turn-link"
                >{{ s.traceId.slice(0, 12) }}</a
              >
              <span
                v-if="s.itemRef !== null || s.spanId !== null"
                class="block text-xs text-muted-foreground"
                >On one {{ s.itemRef !== null ? "document" : "step" }}</span
              >
            </TableCell>
            <TableCell
              :class="CARD_CELL"
              class="max-w-[60ch] whitespace-normal max-md:col-span-2 max-md:row-start-2"
            >
              <span
                class="[overflow-wrap:anywhere] whitespace-pre-wrap tabular-nums"
                data-testid="evals-score-value"
                >{{ scoreValueText(s) }}</span
              >
              <span
                v-if="s.comment !== null"
                class="block [overflow-wrap:anywhere] text-xs text-muted-foreground"
                >{{ s.comment }}</span
              >
            </TableCell>
            <TableCell
              :class="[CARD_CELL, CARD_LABELLED]"
              class="max-md:col-span-2"
              data-label="From"
              >{{ scoreAuthor(s) }}</TableCell
            >
            <TableCell
              :class="CARD_CELL"
              class="text-muted-foreground max-md:col-start-2 max-md:row-start-1"
              >{{ formatDateTime(s.createdAt) }}</TableCell
            >
          </TableRow>
        </TableBody>
      </Table>
      <PaginationBar
        class="px-4 pb-3"
        :shown="rows.length"
        noun="scores"
        :has-newer="pager.hasNewer.value"
        :has-older="query.data.value?.nextCursor != null"
        :busy="query.isFetching.value"
        @newer="pager.newer()"
        @older="
          query.data.value?.nextCursor != null &&
          pager.older(query.data.value.nextCursor)
        "
      />
    </template>
  </section>
</template>
