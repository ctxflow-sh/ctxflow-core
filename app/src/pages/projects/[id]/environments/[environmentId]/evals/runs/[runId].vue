<script setup lang="ts">
/**
 * One judge run (route `/evals/runs/:runId`): its progress, read again while it is on its way, what was scored,
 * skipped and failed with the reasons, a stop button and its turns.
 */
import { keepPreviousData, useMutation, useQuery } from "@tanstack/vue-query";
import { useIntervalFn, useTitle } from "@vueuse/core";
import { computed, nextTick, ref, watch, watchEffect } from "vue";
import { RouterLink, useRoute, useRouter } from "vue-router";
import EdgePage from "@/components/app/EdgePage.vue";
import RunTurn from "@/components/judges/RunTurn.vue";
import StaleNotice from "@/components/judges/StaleNotice.vue";
import EnvironmentBoundary from "@/components/views/EnvironmentBoundary.vue";
import PaginationBar from "@/components/views/PaginationBar.vue";
import PanelEmpty from "@/components/views/PanelEmpty.vue";
import SelectField from "@/components/views/SelectField.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { Button } from "@/components/ui/button";
import { Progress } from "@/components/ui/progress";
import { Skeleton } from "@/components/ui/skeleton";
import { useEnvironmentView } from "@/composables/useEnvironmentView";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { useEvaluatorRights } from "@/composables/useEvaluatorRights";
import { usePersonName } from "@/composables/usePersonName";
import { useQueryParam } from "@/composables/useQueryParam";
import { useUrlCursor } from "@/composables/useUrlCursor";
import { errorMessage, isNotFound } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import {
  formatCount,
  isLive,
  reasonText,
  RUN_POLL_MS,
  RUN_STATUS_LABELS,
  stopText,
  ctxflowVersionsNote,
  isSettling,
  reasonRows,
  SETTLE_MS,
} from "@/lib/judges";
import { useOrgRole } from "@/composables/useOrgRole";
import { evalsSettingsPath } from "@/lib/evals";
import {
  cancelEvaluatorRunMutation,
  getEvaluatorRunOptions,
  listEvaluatorRunItemsOptions,
  listEvaluatorsOptions,
  listEvaluatorVersionsOptions,
  listScoresOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { EvalsRunBody } from "@/generated/api/types.gen";

const env = useEnvironmentView();
useTitle(() => `Judge run · ${env.environmentName.value} · ctxflow`);
const route = useRoute();
const router = useRouter();
const param = useQueryParam();
const pathOf = useEnvPathOf();
const pager = useUrlCursor("cursor");
const person = usePersonName();
const { canRun } = useEvaluatorRights();
const runId = computed(() => String(route.params.runId));
const path = computed(() => ({
  projectId: env.projectId,
  environmentId: env.environmentId,
  runId: runId.value,
}));

/** A stopped run whose numbers can still grow: it is still read. */
const settling = ref(false);
const query = useQuery(
  computed(() => {
    // Read here, not in the callback: the options have to change when it does.
    const settles = settling.value;
    return {
      ...getEvaluatorRunOptions({ path: path.value }),
      refetchInterval: (q: { state: { data?: EvalsRunBody } }) =>
        settles || (q.state.data !== undefined && isLive(q.state.data))
          ? RUN_POLL_MS
          : false,
    };
  }),
);
const run = computed(() => query.data.value);
const live = computed(() => run.value !== undefined && isLive(run.value));
const { can } = useOrgRole();
/** Where what stopped the run can be put right; null when there is no such place, or not for this person. */
const stopLink = computed(() => {
  const reason = run.value?.stopReason ?? null;
  if (reason === null) return null;
  const { tab } = stopText(reason);
  if (tab !== undefined)
    return {
      to: evalsSettingsPath(env.projectId, tab),
      label: "Open Evals settings",
    };
  if (reason !== "text_storage_off" || !can({ project: ["update"] }))
    return null;
  return {
    to: `/projects/${encodeURIComponent(env.projectId)}?tab=settings`,
    label: "Open project settings",
  };
});
const now = ref(Date.now());
useIntervalFn(() => (now.value = Date.now()), RUN_POLL_MS);
/** When this page saw the run stop: the clock of the browser can differ from the one of the server. */
const stoppedSeen = ref(0);
watch(
  () => run.value?.status,
  (next, before) => {
    if (next === "cancelled" && before !== undefined && before !== next)
      stoppedSeen.value = Date.now();
  },
);
watchEffect(() => {
  const r = run.value;
  const time = now.value;
  settling.value =
    r !== undefined &&
    r.status === "cancelled" &&
    (isSettling(r, time) || time - stoppedSeen.value < SETTLE_MS);
});
const done = computed(() => {
  const r = run.value;
  return r === undefined ? 0 : r.scored + r.skipped + r.failed;
});
const percent = computed(() => {
  const total = run.value?.total ?? 0;
  return total === 0 ? 0 : Math.round((done.value / total) * 100);
});

const evaluators = useQuery(
  listEvaluatorsOptions({ path: { projectId: env.projectId } }),
);
const versions = useQuery(
  computed(() => ({
    ...listEvaluatorVersionsOptions({
      path: {
        projectId: env.projectId,
        evaluatorId: run.value?.evaluatorId ?? "",
      },
    }),
    enabled: run.value?.version.source === "project",
  })),
);
const versionsNote = computed(() =>
  ctxflowVersionsNote(versions.data.value ?? []),
);
const fieldId = computed(
  () =>
    evaluators.data.value?.find((e) => e.id === run.value?.evaluatorId)
      ?.fieldId ?? null,
);

const statusFilters = computed(() => [
  { value: "", label: "All" },
  { value: "scored", label: "Scored" },
  { value: "skipped", label: "Skipped" },
  { value: "failed", label: "Failed" },
  { value: "pending", label: live.value ? "Waiting" : "Not judged" },
]);
const status = computed({
  get: () => {
    const raw = param("status");
    return (
      (["scored", "skipped", "failed", "pending"] as const).find(
        (s) => s === raw,
      ) ?? ""
    );
  },
  set: (value: string) => {
    // The list starts again at its first page; a parameter with no value leaves the URL.
    const page = Object.fromEntries(
      pager.params.map((name) => [name, undefined]),
    );
    void router.push({
      query: { ...route.query, ...page, status: value || undefined },
    });
  },
});

const items = useQuery(
  computed(() => ({
    ...listEvaluatorRunItemsOptions({
      path: path.value,
      query: {
        ...(status.value === "" ? {} : { status: status.value }),
        ...(pager.cursor.value === undefined
          ? {}
          : { cursor: pager.cursor.value }),
        limit: 25,
      },
    }),
    placeholderData: keepPreviousData,
    refetchInterval:
      live.value || settling.value ? RUN_POLL_MS : (false as const),
  })),
);

// The newest scores of the judge: most turns of the page find their question and turn link here.
const scores = useQuery(
  computed(() => ({
    ...listScoresOptions({
      path: {
        projectId: env.projectId,
        environmentId: env.environmentId,
      },
      query: {
        fieldId: fieldId.value ?? "",
        source: "judge",
        author: run.value?.evaluatorId ?? "",
        limit: 100,
      },
    }),
    enabled: fieldId.value !== null && run.value !== undefined,
  })),
);
const listed = computed(
  () =>
    new Map(
      (scores.data.value?.items ?? []).map((s) => [s.traceId, s] as const),
    ),
);
// When the run moves on or ends, the turns and their scores are read once more.
watch(
  () => [
    run.value?.scored,
    run.value?.skipped,
    run.value?.failed,
    run.value?.status,
  ],
  (_, [before]) => {
    if (before === undefined) return;
    void items.refetch();
    void scores.refetch();
  },
);

/** The run shown is old: reading it again fails, or waits for the network. */
const stale = computed(
  () =>
    run.value !== undefined &&
    (query.isError.value || query.fetchStatus.value === "paused"),
);
function reload(): void {
  void query.refetch();
  void items.refetch();
}

/** Said to a screen reader when the run ends while the page is open. */
const announcement = ref("");
const heading = ref<HTMLElement | null>(null);
/** Puts the focus on the run when what had it left the page (the launch dialog, the stop button). */
async function holdFocus(): Promise<void> {
  await nextTick();
  if (document.activeElement === document.body) heading.value?.focus();
}
watch(
  () => run.value?.status,
  (next, before) => {
    if (before === undefined) return void holdFocus();
    const r = run.value;
    if (r === undefined || next === undefined || isLive(r)) return;
    if (before !== "queued" && before !== "running") return;
    announcement.value = `The run ended: ${RUN_STATUS_LABELS[next]}. ${r.scored} scored, ${r.skipped} skipped, ${r.failed} failed.`;
    void holdFocus();
  },
);

watch(settling, (is, was) => {
  const r = run.value;
  if (is || !was || r === undefined) return;
  announcement.value = `The numbers are final: ${r.scored} scored, ${r.skipped} skipped, ${r.failed} failed.`;
});

const cancel = useMutation(cancelEvaluatorRunMutation());
/** A stop was asked for here and the run has not ended yet. */
const stopping = ref(false);
const stopError = ref("");
async function stop(): Promise<void> {
  stopError.value = "";
  try {
    await cancel.mutateAsync({ path: path.value });
    stopping.value = true;
    await query.refetch();
  } catch (e) {
    stopError.value = errorMessage(e, "Could not stop the run.");
  }
}

const scoresLink = computed(() =>
  fieldId.value === null
    ? null
    : {
        path: pathOf("evals"),
        query: { scoreFieldId: fieldId.value, scoreSource: "judge" },
      },
);
</script>

<template>
  <EnvironmentBoundary :env="env">
    <EdgePage data-testid="judge-run-page">
      <ViewHeader title="Judge run">
        <RouterLink
          :to="pathOf('evals/evaluators')"
          class="text-sm text-muted-foreground hover:underline"
          data-testid="judge-run-back"
          >Back to evaluators</RouterLink
        >
      </ViewHeader>

      <p class="sr-only" role="status" data-testid="judge-run-announcement">
        {{ announcement }}
      </p>
      <PanelEmpty
        v-if="!canRun && query.isError.value"
        data-testid="judge-runs-forbidden"
      >
        Members, admins and owners see runs.
      </PanelEmpty>
      <PanelEmpty
        v-else-if="
          run === undefined &&
          query.isError.value &&
          isNotFound(query.error.value)
        "
        data-testid="judge-run-missing"
      >
        This run does not exist in this environment.
      </PanelEmpty>
      <ViewError
        v-else-if="run === undefined && query.isError.value"
        class="m-4"
        what="the run"
        @retry="query.refetch()"
      />
      <div
        v-else-if="run === undefined"
        class="flex flex-col gap-2 p-4"
        aria-busy="true"
        data-testid="judge-run-loading"
      >
        <Skeleton class="h-8 w-full" />
        <Skeleton class="h-24 w-full" />
      </div>
      <template v-else>
        <StaleNotice v-if="stale" what="This run" @retry="reload" />
        <section
          class="flex flex-col gap-3 border-b border-border p-4"
          aria-label="Progress"
        >
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h2
              ref="heading"
              tabindex="-1"
              class="rounded-sm text-base font-semibold [overflow-wrap:anywhere] outline-none focus-visible:ring-[3px] focus-visible:ring-ring/50"
            >
              {{ run.evaluatorName }}
              <span
                class="ml-2 text-sm font-normal"
                :class="
                  run.status === 'failed'
                    ? 'text-destructive'
                    : 'text-muted-foreground'
                "
                data-testid="judge-run-status"
                :data-status="run.status"
                >{{ stale && live ? "Last seen: " : ""
                }}{{ RUN_STATUS_LABELS[run.status] }}</span
              >
            </h2>
            <Button
              v-if="live && canRun"
              variant="outline"
              size="sm"
              :disabled="cancel.isPending.value || stopping"
              data-testid="judge-run-stop"
              @click="stop"
              >{{ stopping ? "Stopping…" : "Stop run" }}</Button
            >
          </div>
          <div
            class="flex flex-col gap-1.5"
            data-testid="judge-run-progress"
            :data-done="done"
            :data-total="run.total"
          >
            <p class="text-sm tabular-nums" role="status">
              {{ formatCount(done) }} of {{ formatCount(run.total) }} turns
            </p>
            <Progress
              :model-value="percent"
              aria-label="Turns done"
              class="max-w-xl"
            />
          </div>
          <p
            v-if="stopError"
            role="alert"
            class="text-sm text-destructive"
            data-testid="judge-run-stop-error"
          >
            {{ stopError }}
          </p>
          <p
            v-if="live"
            class="text-[13px] text-muted-foreground"
            data-testid="judge-run-hint"
          >
            You can leave this page. If you stop the run, the scores already
            saved stay, and calls already sent to the model can still add some.
          </p>
          <p
            v-else-if="settling"
            class="text-sm"
            data-testid="judge-run-settling"
          >
            The run was stopped. Calls already sent to the model can still end
            and add scores, so these numbers are not final yet: this page keeps
            reading them.
          </p>
          <p
            v-else-if="run.status === 'cancelled'"
            class="text-sm"
            data-testid="judge-run-stopped"
          >
            The run was stopped. The {{ formatCount(run.scored) }}
            {{ run.scored === 1 ? "score" : "scores" }} already saved
            {{ run.scored === 1 ? "stays" : "stay" }}; the other turns were not
            judged.
          </p>
          <div
            v-if="run.stopReason !== null"
            role="alert"
            class="max-w-xl rounded-md border border-destructive/50 p-3 text-sm"
            data-testid="judge-run-stop-reason"
          >
            <p class="font-medium text-destructive">
              {{ stopText(run.stopReason).reason }}.
            </p>
            <p class="mt-1">
              {{ stopText(run.stopReason).action }}
              <RouterLink
                v-if="stopLink !== null"
                :to="stopLink.to"
                class="text-primary underline-offset-4 hover:underline"
                data-testid="judge-run-stop-link"
                >{{ stopLink.label }}</RouterLink
              >
            </p>
            <p v-if="run.pending > 0" class="mt-1">
              {{ formatCount(run.pending) }}
              {{ run.pending === 1 ? "turn was" : "turns were" }} not judged.
              The scores already saved stay.
            </p>
          </div>

          <dl
            class="grid max-w-xl grid-cols-[minmax(0,1fr)_auto] gap-x-6 gap-y-1 text-sm"
            data-testid="judge-run-counts"
          >
            <dt>Scored</dt>
            <dd class="text-right tabular-nums" data-testid="judge-run-scored">
              {{ formatCount(run.scored) }}
            </dd>
            <dt>Skipped, with no score</dt>
            <dd class="text-right tabular-nums" data-testid="judge-run-skipped">
              {{ formatCount(run.skipped) }}
            </dd>
            <dt :class="run.failed > 0 && 'text-destructive'">Failed</dt>
            <dd
              class="text-right tabular-nums"
              :class="run.failed > 0 && 'text-destructive'"
              data-testid="judge-run-failed"
            >
              {{ formatCount(run.failed) }}
            </dd>
            <dt>Tokens used, in / out</dt>
            <dd class="text-right tabular-nums" data-testid="judge-run-used">
              {{ formatCount(run.inputTokens) }} /
              {{ formatCount(run.outputTokens) }}
            </dd>
          </dl>
          <p class="text-[13px] text-muted-foreground">
            Calls that did not answer in time are not counted, though your
            provider can bill them.
          </p>
          <ul
            v-if="run.reasons.length > 0"
            class="max-w-xl text-[13px]"
            data-testid="judge-run-reasons"
          >
            <li
              v-for="r in reasonRows(run.reasons)"
              :key="`${r.status}-${r.reason}`"
              class="flex justify-between gap-4"
              :data-reason="r.reason"
              :data-status="r.status"
            >
              <span
                >{{ r.status === "skipped" ? "Skipped" : "Failed" }}:
                {{ reasonText(r.reason) }}</span
              >
              <span class="tabular-nums">{{ formatCount(r.count) }}</span>
            </li>
          </ul>
          <p v-if="scoresLink !== null && run.scored > 0" class="text-sm">
            <RouterLink
              :to="scoresLink"
              class="text-primary underline-offset-4 hover:underline"
              data-testid="judge-run-see-scores"
              >See the judge scores of this field</RouterLink
            >
          </p>
        </section>

        <section
          class="flex flex-col gap-2 border-b border-border p-4 text-sm"
          aria-label="What was run"
        >
          <p
            class="[overflow-wrap:anywhere] text-muted-foreground"
            data-testid="judge-run-summary"
          >
            Model <span class="font-mono">{{ run.model }}</span> with
            {{ run.connectionName ?? "a deleted connection" }}. Turns from
            {{ formatDateTime(run.filter.from) }} to
            {{ formatDateTime(run.filter.to) }},
            {{ run.filter.agent ?? "any agent" }},
            {{
              run.filter.onlyUnscored
                ? "only those with no score yet"
                : "with or without a score"
            }}, at most {{ formatCount(run.filter.limit) }}. Asked by
            {{ person(run.requestedBy) }} on
            {{ formatDateTime(run.createdAt) }}.
          </p>
          <p
            v-if="run.version.source === 'project' && versionsNote !== ''"
            class="text-[13px]"
            data-testid="judge-run-versions-note"
          >
            {{ versionsNote }}
          </p>
          <details data-testid="judge-run-prompt">
            <summary class="cursor-pointer">
              Prompt used:
              {{
                run.version.source === "ctxflow"
                  ? "ctxflow prompt"
                  : `project prompt, version ${run.version.version}`
              }}
            </summary>
            <pre
              class="mt-2 max-h-72 overflow-auto rounded-md border border-border p-3 font-mono text-xs [overflow-wrap:anywhere] whitespace-pre-wrap"
              tabindex="0"
              >{{ run.version.instructions }}</pre>
          </details>
        </section>

        <section aria-label="Turns of the run">
          <div
            class="flex flex-wrap items-center gap-3 border-b border-border px-4 py-2"
          >
            <h2 class="text-sm font-semibold">Turns</h2>
            <SelectField
              v-model="status"
              :options="statusFilters"
              label="Show"
              testid="judge-run-filter"
            />
          </div>
          <ViewError
            v-if="items.isError.value && items.data.value === undefined"
            class="m-4"
            what="the turns"
            @retry="items.refetch()"
          />
          <div
            v-else-if="items.data.value === undefined"
            class="flex flex-col gap-2 p-4"
            aria-busy="true"
          >
            <Skeleton class="h-8 w-full" />
          </div>
          <PanelEmpty
            v-else-if="items.data.value.items.length === 0"
            data-testid="judge-run-turns-empty"
          >
            No turn to show.
          </PanelEmpty>
          <template v-else>
            <ul class="divide-y divide-border border-b border-border">
              <RunTurn
                v-for="item in items.data.value.items"
                :key="item.traceId"
                :project-id="env.projectId"
                :environment-id="env.environmentId"
                :item="item"
                :run-id="run.id"
                :run-created-at="run.createdAt"
                :ended="!live && !(settling && item.status === 'running')"
                :field-id="fieldId"
                :evaluator-id="run.evaluatorId"
                :listed="listed.get(item.traceId) ?? null"
                :settled="scores.isFetched.value"
              />
            </ul>
            <PaginationBar
              class="px-4 pb-3"
              :shown="items.data.value.items.length"
              noun="turns"
              order="by trace id"
              :has-newer="pager.hasNewer.value"
              :has-older="items.data.value.nextCursor !== null"
              @newer="pager.newer()"
              @older="
                items.data.value.nextCursor !== null &&
                pager.older(items.data.value.nextCursor)
              "
            />
          </template>
        </section>
      </template>
    </EdgePage>
  </EnvironmentBoundary>
</template>
