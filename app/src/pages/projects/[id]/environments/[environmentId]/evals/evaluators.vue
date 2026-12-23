<script setup lang="ts">
/** Judges of the project and their runs in this environment (route `/evals/evaluators`). */
import { useQuery } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref } from "vue";
import { RouterLink } from "vue-router";
import EdgePage from "@/components/app/EdgePage.vue";
import RunDialog from "@/components/judges/RunDialog.vue";
import StaleNotice from "@/components/judges/StaleNotice.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import LinkTabs from "@/components/views/LinkTabs.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { useEvaluatorRights } from "@/composables/useEvaluatorRights";
import { usePersonName } from "@/composables/usePersonName";
import { useUrlCursor } from "@/composables/useUrlCursor";
import { formatDateTime } from "@/lib/format";
import {
  formatCount,
  isLive,
  isSettling,
  judgeField,
  promptName,
  reasonText,
  RUN_POLL_MS,
  RUN_STATUS_LABELS,
} from "@/lib/judges";
import { evalsSettingsPath, evalsTabs } from "@/lib/evals";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_LABELLED,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import {
  listEvaluatorRunsOptions,
  listEvaluatorsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { EvalsRunPageBody } from "@/generated/api/types.gen";

const env = useEnvironmentView();
useTitle(() => `Evaluators · ${env.environmentName.value} · ctxflow`);
const pathOf = useEnvPathOf();
const pager = useUrlCursor("cursor");
const person = usePersonName();
const { canRun, canConfigure } = useEvaluatorRights();
const path = {
  projectId: env.projectId,
  environmentId: env.environmentId,
};

const evaluators = useQuery(
  listEvaluatorsOptions({ path: { projectId: env.projectId } }),
);
const runs = useQuery(
  computed(() => ({
    ...listEvaluatorRunsOptions({
      path,
      query: {
        ...(pager.cursor.value === undefined
          ? {}
          : { cursor: pager.cursor.value }),
        limit: 20,
      },
    }),
    enabled: canRun.value,
    refetchInterval: (query: { state: { data?: EvalsRunPageBody } }) =>
      query.state.data?.items.some(
        (r) => isLive(r) || isSettling(r, Date.now()),
      )
        ? RUN_POLL_MS
        : false,
  })),
);
const rows = computed(() => runs.data.value?.items ?? []);

const dialogOpen = ref(false);
const picked = ref("");
function openDialog(evaluatorId: string): void {
  picked.value = evaluatorId;
  dialogOpen.value = true;
}
const settings = evalsSettingsPath(env.projectId, "judge-prompts");
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage data-testid="evals-evaluators">
      <ViewHeader title="Evals" />
      <Toolbar>
        <template #leading>
          <LinkTabs
            :tabs="evalsTabs(pathOf)"
            current="evaluators"
            label="Evals"
            testid="evals-tabs"
            item-testid="evals-tab-"
          />
        </template>
        <template v-if="canRun" #trailing>
          <Button size="xs" data-testid="judge-run-open" @click="openDialog('')"
            >Run a judge</Button
          >
        </template>
      </Toolbar>

      <section aria-label="Judges" class="border-b border-border">
        <h2 class="border-b border-border px-4 py-2 text-sm font-semibold">
          Judges
        </h2>
        <p
          class="border-b border-border px-4 py-2 text-sm text-muted-foreground"
        >
          A run starts with the default model of the judge, if it has one, and
          it can be changed for that run.
        </p>
        <ViewError
          v-if="evaluators.isError.value"
          class="m-4"
          what="the judges"
          @retry="evaluators.refetch()"
        />
        <div
          v-else-if="evaluators.data.value === undefined"
          class="flex flex-col gap-2 p-4"
          aria-busy="true"
        >
          <Skeleton class="h-10 w-full" />
          <Skeleton class="h-10 w-full" />
        </div>
        <PanelEmpty v-else-if="evaluators.data.value.length === 0">
          This project has no judge.
        </PanelEmpty>
        <ul v-else class="divide-y divide-border">
          <li
            v-for="e in evaluators.data.value"
            :key="e.id"
            class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-2.5"
            data-testid="judge-row"
            :data-judge="e.name"
          >
            <div class="min-w-0 flex-1 basis-64">
              <p class="text-sm font-medium [overflow-wrap:anywhere]">
                {{ e.name }}
              </p>
              <p
                class="text-[13px] [overflow-wrap:anywhere] text-muted-foreground"
              >
                Fills {{ judgeField(e) }} · {{ promptName(e) }}
                <template v-if="e.fieldArchived">
                  · Cannot run: its field was removed</template
                >
              </p>
            </div>
            <div class="flex items-center gap-2">
              <Button variant="outline" size="sm" as-child>
                <RouterLink
                  :to="settings"
                  :aria-label="`${canConfigure ? 'Edit' : 'See'} the prompt of ${e.name}`"
                  data-testid="judge-prompt-link"
                  >{{ canConfigure ? "Edit prompt" : "See prompt" }}</RouterLink
                >
              </Button>
              <Button
                v-if="canRun"
                variant="outline"
                size="sm"
                :disabled="e.fieldArchived"
                :aria-label="`Run ${e.name}`"
                data-testid="judge-row-run"
                @click="openDialog(e.id)"
                >Run</Button
              >
            </div>
          </li>
        </ul>
      </section>

      <section aria-label="Runs">
        <h2 class="border-b border-border px-4 py-2 text-sm font-semibold">
          Runs
        </h2>
        <PanelEmpty v-if="!canRun" data-testid="judge-runs-forbidden">
          Members, admins and owners see and launch runs.
        </PanelEmpty>
        <ViewError
          v-else-if="runs.isError.value && runs.data.value === undefined"
          class="m-4"
          what="the runs"
          @retry="runs.refetch()"
        />
        <div
          v-else-if="runs.data.value === undefined"
          class="flex flex-col gap-2 p-4"
          aria-busy="true"
          data-testid="judge-runs-loading"
        >
          <Skeleton class="h-10 w-full" />
          <Skeleton class="h-10 w-full" />
        </div>
        <PanelEmpty
          v-else-if="rows.length === 0"
          data-testid="judge-runs-empty"
        >
          No run yet. Run a judge to score past turns.
        </PanelEmpty>
        <template v-else>
          <StaleNotice
            v-if="runs.isError.value || runs.fetchStatus.value === 'paused'"
            what="This list"
            @retry="runs.refetch()"
          />
          <Table :class="CARD_TABLE">
            <TableHeader :class="CARD_HEAD">
              <TableRow>
                <TableHead>Run</TableHead>
                <TableHead>Status</TableHead>
                <TableHead>Scored</TableHead>
                <TableHead>Skipped</TableHead>
                <TableHead>Failed</TableHead>
                <TableHead>Tokens (in / out)</TableHead>
                <TableHead>Asked by</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody :class="CARD_BODY">
              <TableRow
                v-for="r in rows"
                :key="r.id"
                :class="CARD_ROW"
                class="align-top"
                data-testid="judge-run-row"
              >
                <TableCell :class="CARD_CELL">
                  <RouterLink
                    :to="pathOf(`evals/runs/${encodeURIComponent(r.id)}`)"
                    class="rounded-sm [overflow-wrap:anywhere] text-primary underline-offset-4 outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/50"
                    data-testid="judge-run-link"
                    >{{ r.evaluatorName }} ·
                    {{ formatDateTime(r.createdAt) }}</RouterLink
                  >
                </TableCell>
                <TableCell
                  :class="CARD_CELL"
                  class="max-md:col-span-2"
                  data-testid="judge-run-status"
                  :data-status="r.status"
                >
                  <span :class="r.status === 'failed' && 'text-destructive'">{{
                    RUN_STATUS_LABELS[r.status]
                  }}</span>
                  <span
                    v-if="r.stopReason !== null"
                    class="block text-xs whitespace-normal text-muted-foreground"
                    >{{ reasonText(r.stopReason) }}</span
                  >
                </TableCell>
                <TableCell
                  :class="[CARD_CELL, CARD_LABELLED]"
                  class="tabular-nums max-md:col-span-2"
                  data-label="Scored"
                  >{{ formatCount(r.scored) }} of
                  {{ formatCount(r.total) }}</TableCell
                >
                <TableCell
                  :class="[CARD_CELL, CARD_LABELLED]"
                  class="tabular-nums max-md:col-span-2"
                  data-label="Skipped"
                  >{{ formatCount(r.skipped) }}</TableCell
                >
                <TableCell
                  :class="[CARD_CELL, CARD_LABELLED]"
                  class="tabular-nums max-md:col-span-2"
                  data-label="Failed"
                  >{{ formatCount(r.failed) }}</TableCell
                >
                <TableCell
                  :class="[CARD_CELL, CARD_LABELLED]"
                  class="tabular-nums max-md:col-span-2"
                  data-label="Tokens in / out"
                  >{{ formatCount(r.inputTokens) }} /
                  {{ formatCount(r.outputTokens) }}</TableCell
                >
                <TableCell
                  :class="[CARD_CELL, CARD_LABELLED]"
                  class="max-md:col-span-2"
                  data-label="Asked by"
                  >{{ person(r.requestedBy) }}</TableCell
                >
              </TableRow>
            </TableBody>
          </Table>
          <PaginationBar
            class="px-4 pb-3"
            :shown="rows.length"
            noun="runs"
            :has-newer="pager.hasNewer.value"
            :has-older="runs.data.value.nextCursor !== null"
            @newer="pager.newer()"
            @older="
              runs.data.value.nextCursor !== null &&
              pager.older(runs.data.value.nextCursor)
            "
          />
        </template>
      </section>

      <RunDialog
        v-model:open="dialogOpen"
        v-bind="path"
        :evaluator-id="picked"
      />
    </EdgePage>
  </EnvironmentBoundary>
</template>
