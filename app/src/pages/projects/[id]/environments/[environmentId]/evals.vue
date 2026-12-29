<script setup lang="ts">
/**
 * Evals of an environment (route `/evals`): the scores of each field in the range, split by source. A chosen field
 * (`?scoreFieldId=`) lists its scores with their turns. A further page of the section is one more tab.
 */
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, nextTick, ref, watch } from "vue";
import { useRoute, type RouteLocationRaw } from "vue-router";
import EdgePage from "@/components/app/EdgePage.vue";
import RangePicker from "@/components/app/RangePicker.vue";
import FieldScoreList from "@/components/scores/FieldScoreList.vue";
import ScoreLegend from "@/components/scores/ScoreLegend.vue";
import ScoreOverviewTable from "@/components/scores/ScoreOverviewTable.vue";
import ScoresElsewhere from "@/components/scores/ScoresElsewhere.vue";
import BusyRegion from "@/components/views/BusyRegion.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import EnvironmentGate from "@/components/views/EnvironmentGate.vue";
import LinkTabs from "@/components/views/LinkTabs.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Skeleton } from "@/components/ui/skeleton";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { useQueryParam } from "@/composables/useQueryParam";
import { useViewLoading } from "@/composables/useViewLoading";
import { useViewReads, useWindowRead } from "@/composables/useWindowRead";
import { evalsTabs } from "@/lib/evals";
import { rangePhrase, rangeText } from "@/lib/range";
import { overviewOf } from "@/lib/score-overview";
import { SCORE_FILTER_KEYS } from "@/lib/scores";
import {
  getScoreSummaryOptions,
  listScoreConfigsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";

const env = useEnvironmentView();
useTitle(() => `Evals · ${env.environmentName.value} · ctxflow`);
const route = useRoute();
const param = useQueryParam();
const pathOf = useEnvPathOf();
const path = {
  projectId: env.projectId,
  environmentId: env.environmentId,
};

const reads = useViewReads("Scores", env, { window: "calls" });
const {
  data: summary,
  error: summaryError,
  refresh,
} = useWindowRead(reads, {
  query: () =>
    getScoreSummaryOptions({ path, query: { ...env.callWindow.value } }),
});
const loading = useViewLoading(reads);
env.refreshWhenReady(refresh);

// Removed fields too: their past scores are still there to read. It also gives the order of the rows.
const configs = useQuery(
  listScoreConfigsOptions({
    path: { projectId: env.projectId },
    query: { includeArchived: true },
  }),
);

const rows = computed(() =>
  overviewOf(summary.value?.items ?? [], configs.data.value ?? []),
);
/** Fields of answers and of conversations are never in one table. */
const groups = computed(() =>
  [
    {
      heading: "Answer field",
      fields: rows.value.filter((f) => !f.ofConversations),
    },
    {
      heading: "Conversation field",
      fields: rows.value.filter((f) => f.ofConversations),
    },
  ].filter((g) => g.fields.length > 0),
);
const selected = computed(
  () => configs.data.value?.find((f) => f.id === param("scoreFieldId")) ?? null,
);
const rangeName = computed(() =>
  env.callWindowNote.value === null
    ? rangePhrase(env.rangePreset.value, env.range.value)
    : "the last 30 days of this range",
);

/** This URL with a field open: its filters and its page start again. */
function linkTo(fieldId: string): RouteLocationRaw {
  const drop: readonly string[] = [
    ...SCORE_FILTER_KEYS,
    "cursor",
    "cursor_trail",
  ];
  const rest = Object.fromEntries(
    Object.entries(route.query).filter(([key]) => !drop.includes(key)),
  );
  return { path: route.path, query: { ...rest, scoreFieldId: fieldId } };
}

// The keyboard follows a chosen field to its scores.
const list = ref<InstanceType<typeof FieldScoreList> | null>(null);
watch(
  () => param("scoreFieldId"),
  async (id) => {
    if (id === "") return;
    await nextTick();
    list.value?.focus();
  },
);
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage data-testid="evals-scores">
      <RangePicker
        :preset="env.rangePreset.value"
        :range="env.range.value"
        v-bind="loading.picker.value"
        scored
        @select="env.setRange"
        @apply="env.setCustomRange"
      />
      <ViewHeader title="Evals" />
      <Toolbar>
        <template #leading>
          <LinkTabs
            :tabs="evalsTabs(pathOf)"
            current="scores"
            label="Evals"
            testid="evals-tabs"
            item-testid="evals-tab-"
          />
        </template>
      </Toolbar>
      <EnvironmentGate
        :state="env.state.value"
        :loading="loading"
        :caps="env.caps.value"
        :keys-href="env.keysHref"
        :keys="env.keys.value"
        @check="env.recheck"
      >
        <p
          v-if="env.callWindowNote.value !== null"
          class="border-b border-border px-4 py-2 text-sm text-muted-foreground"
          data-testid="evals-window-note"
        >
          Scores cover at most 30 days: this shows
          {{ rangeText(env.callWindow.value.from, env.callWindow.value.to) }}.
        </p>
        <ViewError
          v-if="summaryError || configs.isError.value"
          class="m-4"
          what="the scores"
          @retry="
            refresh();
            configs.refetch();
          "
        />
        <div
          v-else-if="!summary || !configs.data.value"
          class="flex flex-col gap-2 p-4"
          data-testid="evals-loading"
        >
          <Skeleton class="h-10 w-full" />
          <Skeleton class="h-10 w-full" />
          <Skeleton class="h-10 w-full" />
        </div>
        <BusyRegion v-else v-bind="loading.region.value" class="flex flex-col">
          <ScoresElsewhere
            v-if="rows.length === 0 && selected === null"
            v-bind="path"
            :range="rangeName"
            @show="env.setCustomRange"
          />
          <template v-else>
            <ScoreOverviewTable
              v-for="g in groups"
              :key="g.heading"
              :heading="g.heading"
              :fields="g.fields"
              :selected="selected?.id ?? null"
              :link-to="linkTo"
            />
            <ScoreLegend v-if="rows.length > 0" class="px-4 py-3" />
            <FieldScoreList
              v-if="selected !== null"
              ref="list"
              :key="selected.id"
              v-bind="path"
              :field="selected"
              :range="env.callWindow.value"
            />
          </template>
        </BusyRegion>
      </EnvironmentGate>
    </EdgePage>
  </EnvironmentBoundary>
</template>
