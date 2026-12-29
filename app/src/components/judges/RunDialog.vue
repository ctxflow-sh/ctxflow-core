<script setup lang="ts">
/**
 * Launch of a judge run. Before it can be launched the dialog says how many turns, about how many input tokens, what
 * is skipped and why, who pays, and which text goes to which provider. The run sends the filter that was estimated.
 */
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import { RouterLink, useRouter } from "vue-router";
import ConnectionModelFields from "@/components/judges/ConnectionModelFields.vue";
import SelectField from "@/components/views/SelectField.vue";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { useEnvPathOf } from "@/composables/useEnvPathOf";
import { useOrgRole } from "@/composables/useOrgRole";
import { ApiError, errorMessage, errorStatus } from "@/lib/errors";
import { evalsSettingsPath } from "@/lib/evals";
import {
  defaultModelOf,
  isLive,
  providerAddress,
  reasonText,
  sentBy,
} from "@/lib/judges";
import { MODEL_PROVIDER_LABELS } from "@/lib/model-connections";
import {
  createEvaluatorRunMutation,
  getProjectOptions,
  listEvaluatorRunsOptions,
  listEnvironmentAgentsOptions,
  listEvaluatorRunsQueryKey,
  listEvaluatorsOptions,
  listLlmConnectionsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import type { EvalsRunBody } from "@/generated/api/types.gen";
import { estimateEvaluatorRun } from "@/generated/api/sdk.gen";
import { DAY_MS, formatCount } from "@/lib/format";

const props = defineProps<{
  projectId: string;
  environmentId: string;
  /** The judge chosen when the dialog opens; "" for the first one. */
  evaluatorId: string;
}>();
const open = defineModel<boolean>("open", { required: true });

const router = useRouter();
const pathOf = useEnvPathOf();
const queryClient = useQueryClient();
const { can } = useOrgRole();
const canConnect = computed(() => can({ llmConnection: ["configure"] }));
const path = computed(() => ({
  projectId: props.projectId,
  environmentId: props.environmentId,
}));

const WINDOWS = [
  { value: "1", label: "Last 24 hours" },
  { value: "7", label: "Last 7 days" },
  { value: "30", label: "Last 30 days" },
  { value: "90", label: "Last 90 days" },
];

const judge = ref("");
const days = ref("7");
const agent = ref("");
const onlyUnscored = ref(true);
const limitText = ref("");
const connectionId = ref("");
const model = ref("");
/** The judge whose default model was applied in this opening. */
let appliedFor = "";
/** The person chose or typed since the judge was chosen: no default replaces that. */
let touched = false;
/** The end of the window, fixed while the dialog is open so that the run takes what was estimated. */
const anchor = ref(0);
const failure = ref("");
/** What is not as the dialog showed it when the launch was refused; a new press accepts it. */
const changes = ref<string[]>([]);
/** A launch that failed, with the runs listed at its press, until the list is read again. */
const unread = ref<{
  known: ReadonlySet<string>;
  evaluatorId: string;
  model: string;
} | null>(null);
/** A run that was not listed at the press of a failed launch: it can be that very launch. */
const started = ref<EvalsRunBody | null>(null);

const project = useQuery(
  computed(() => ({
    ...getProjectOptions({ path: { projectId: props.projectId } }),
    enabled: open.value,
  })),
);
const textOff = computed(() => project.data.value?.storeText === false);

const evaluators = useQuery(
  computed(() => ({
    ...listEvaluatorsOptions({ path: { projectId: props.projectId } }),
    enabled: open.value,
  })),
);
const judges = computed(() =>
  (evaluators.data.value ?? []).filter((e) => !e.fieldArchived),
);
const chosen = computed(
  () => judges.value.find((e) => e.id === judge.value) ?? null,
);

const connections = useQuery(
  computed(() => ({
    ...listLlmConnectionsOptions({ path: { projectId: props.projectId } }),
    enabled: open.value,
  })),
);
const usable = computed(() =>
  (connections.data.value ?? []).filter((c) => c.keyState !== "needs_new_key"),
);
/** There are connections and none works: their keys have to be replaced. */
const needsKey = computed(
  () => usable.value.length === 0 && (connections.data.value?.length ?? 0) > 0,
);
const connection = computed(
  () => usable.value.find((c) => c.id === connectionId.value) ?? null,
);

const period = computed(() => ({
  from: new Date(anchor.value - Number(days.value) * DAY_MS).toISOString(),
  to: new Date(anchor.value).toISOString(),
}));

const agents = useQuery(
  computed(() => ({
    ...listEnvironmentAgentsOptions({
      path: { environmentId: props.environmentId },
      query: period.value,
    }),
    enabled: open.value && anchor.value > 0,
  })),
);
const agentOptions = computed(() => [
  { value: "", label: "Any agent" },
  ...(agents.data.value ?? []).map((a) => ({
    value: a.id,
    label: a.name ?? a.id,
  })),
]);

const limit = computed(() => limitText.value.trim());
const limitInvalid = computed(
  () => limit.value !== "" && !/^[1-9]\d*$/.test(limit.value),
);
const filter = computed(() => ({
  ...period.value,
  ...(agent.value === "" ? {} : { agent: agent.value }),
  onlyUnscored: onlyUnscored.value,
  ...(limit.value === "" || limitInvalid.value
    ? {}
    : { limit: Number(limit.value) }),
}));

const estimate = useQuery(
  computed(() => {
    const body = { evaluatorId: judge.value, filter: filter.value };
    const scope = path.value;
    return {
      queryKey: ["evaluator-run-estimate", scope, body],
      queryFn: async ({ signal }: { signal: AbortSignal }) =>
        (
          await estimateEvaluatorRun({
            path: scope,
            body,
            signal,
            throwOnError: true,
          })
        ).data,
      enabled:
        open.value &&
        anchor.value > 0 &&
        chosen.value !== null &&
        !limitInvalid.value &&
        !textOff.value,
      gcTime: 0,
    };
  }),
);
const figures = computed(() =>
  limitInvalid.value || textOff.value ? undefined : estimate.data.value,
);
/** The turns that reach the model: those of the run without the ones left out. */
const sent = computed(() => {
  const f = figures.value;
  if (f === undefined) return 0;
  return Math.max(0, f.turns - f.skipped.reduce((n, s) => n + s.count, 0));
});
/** Said before a number that was scaled from a part of the turns. */
const about = computed(() =>
  figures.value !== undefined && figures.value.examined < figures.value.turns
    ? "about "
    : "",
);

watch(
  open,
  (isOpen) => {
    if (!isOpen) return;
    anchor.value = Date.now();
    judge.value = props.evaluatorId;
    days.value = "7";
    agent.value = "";
    onlyUnscored.value = true;
    limitText.value = "";
    model.value = "";
    appliedFor = "";
    touched = false;
    failure.value = "";
    changes.value = [];
    unread.value = null;
    started.value = null;
  },
  { immediate: true },
);
watch(
  [judges, judge],
  () => {
    if (judge.value === "") judge.value = judges.value[0]?.id ?? "";
  },
  { immediate: true },
);
/** A name of one provider means nothing to another one, so the model goes with its connection. */
function choose(id: string, name = ""): void {
  connectionId.value = id;
  model.value = name;
}
watch(
  usable,
  () => {
    if (connection.value === null) choose(usable.value[0]?.id ?? "");
  },
  { immediate: true },
);
function chooseJudge(id: string): void {
  judge.value = id;
  touched = false;
}
function chooseConnection(id: string): void {
  touched = true;
  choose(id);
}
function writeModel(name: string): void {
  if (name === model.value) return;
  touched = true;
  model.value = name;
}
/** A judge comes with its default model, once per choice of the judge and only from data that was just read. */
watch(
  [
    chosen,
    () => connections.data.value,
    () => evaluators.isFetching.value || connections.isFetching.value,
  ],
  ([judgeNow, list, reading]) => {
    if (!open.value || judgeNow === null || list === undefined || reading)
      return;
    if (judgeNow.id === appliedFor) return;
    appliedFor = judgeNow.id;
    if (touched) return;
    const { use } = defaultModelOf(judgeNow, list);
    if (use === null) model.value = "";
    else choose(use.connectionId, use.model);
  },
  { immediate: true },
);
const defaultNote = computed(() =>
  chosen.value === null || connections.data.value === undefined
    ? ""
    : defaultModelOf(chosen.value, connections.data.value).note,
);

const runs = useQuery(
  computed(() => ({
    ...listEvaluatorRunsOptions({ path: path.value, query: { limit: 20 } }),
    enabled: open.value,
  })),
);
const another = computed(() => runs.data.value?.items.find(isLive) ?? null);

const create = useMutation(createEvaluatorRunMutation());
/** From the press until the run page is open: a second press launches nothing. */
const launching = ref(false);
/** Everything the launch needs is chosen, and what it does is on screen. */
const ready = computed(
  () =>
    !textOff.value &&
    runs.data.value !== undefined &&
    unread.value === null &&
    chosen.value !== null &&
    connection.value !== null &&
    model.value.trim() !== "" &&
    figures.value !== undefined &&
    sent.value > 0,
);

/** The prompt version (null: the ctxflow one) and the address the dialog shows. */
function shown(): { version: number | null; baseUrl: string } {
  return {
    version: chosen.value?.version?.version ?? null,
    baseUrl: connection.value?.baseUrl ?? "",
  };
}

/** Reads the data of the dialog again after a refused launch and names what is not as it was. */
async function reread(seen: ReturnType<typeof shown>): Promise<void> {
  await Promise.all([
    evaluators.refetch(),
    connections.refetch(),
    project.refetch(),
    estimate.refetch(),
  ]);
  const now = shown();
  if (now.version !== seen.version)
    changes.value.push(
      now.version === null
        ? "The judge now uses the ctxflow prompt."
        : "The prompt of this judge is now a newer one of this project.",
    );
  if (connection.value !== null && now.baseUrl !== seen.baseUrl)
    changes.value.push("The address of the connection changed.");
}

/**
 * Reads the runs again after a failed launch: the server can have created the run and the answer be lost. The button
 * stays off until the list is read.
 */
async function findStarted(): Promise<void> {
  const press = unread.value;
  if (press === null) return;
  const { data, isError } = await runs.refetch();
  if (isError || data === undefined) return;
  started.value =
    data.items.find(
      (r) =>
        !press.known.has(r.id) &&
        r.evaluatorId === press.evaluatorId &&
        r.model === press.model,
    ) ?? null;
  unread.value = null;
}

async function launch(): Promise<void> {
  if (!ready.value || launching.value) return;
  launching.value = true;
  failure.value = "";
  changes.value = [];
  started.value = null;
  const seen = shown();
  const press = {
    known: new Set(runs.data.value?.items.map((r) => r.id)),
    evaluatorId: judge.value,
    model: model.value.trim(),
  };
  try {
    const run = await create.mutateAsync({
      path: path.value,
      body: {
        evaluatorId: judge.value,
        connectionId: connectionId.value,
        model: model.value.trim(),
        filter: filter.value,
        expectedEvaluatorVersion: seen.version,
        expectedBaseUrl: seen.baseUrl,
      },
    });
    open.value = false;
    void queryClient.invalidateQueries({
      queryKey: listEvaluatorRunsQueryKey({ path: path.value }),
    });
    await router.push(pathOf(`evals/runs/${encodeURIComponent(run.id)}`));
  } catch (e) {
    failure.value = errorMessage(e, "Could not launch the run.");
    unread.value = press;
    const refused = e instanceof ApiError && e.code === "CONFLICT";
    await Promise.all([findStarted(), refused ? reread(seen) : undefined]);
  } finally {
    launching.value = false;
  }
}

/** Why the run takes fewer turns than the window holds; empty when it takes all of them. */
const leftOut = computed(() => {
  const f = figures.value;
  if (f === undefined || chosen.value === null) return "";
  const count = f.matching - f.turns;
  if (count <= 0) return "";
  const most = Number(limit.value) || f.maxTurns;
  const causes = [
    ...(onlyUnscored.value
      ? [
          `already has a score for ${chosen.value.field}, from a person, an app or a judge`,
        ]
      : []),
    ...(agent.value === "" ? [] : ["is of another agent"]),
    ...(f.turns >= most
      ? [`is over the limit of ${formatCount(most)} (the newest go first)`]
      : []),
  ];
  if (causes.length === 0) return "";
  const others = `The other ${formatCount(count)} ${count === 1 ? "is" : "are"} left out`;
  const which = count === 1 ? "it" : "each one";
  return causes.length === 1
    ? `${others}: ${which} ${causes.join("")}.`
    : `${others}: ${which} ${causes.slice(0, -1).join(", ")} or ${causes.at(-1) ?? ""}.`;
});

const launchLabel = computed(() => {
  if (launching.value) return "Launching…";
  if (estimate.isFetching.value) return "Counting turns…";
  if (sent.value === 0) return "Run";
  return `${started.value === null ? "Run" : "Run again"} on ${about.value}${formatCount(sent.value)} ${sent.value === 1 ? "turn" : "turns"}`;
});

/** A launched dialog leaves the focus to the run page: its opener is gone. */
function keepFocus(event: Event): void {
  if (launching.value) event.preventDefault();
}

const judgeOptions = computed(() =>
  judges.value.map((e) => ({ value: e.id, label: e.name })),
);
const settings = computed(() =>
  evalsSettingsPath(props.projectId, "model-connections"),
);
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent
      class="max-h-[90dvh] overflow-y-auto sm:max-w-xl"
      data-testid="judge-run-dialog"
      @close-auto-focus="keepFocus"
    >
      <form class="flex min-w-0 flex-col gap-4" @submit.prevent="launch">
        <DialogHeader>
          <DialogTitle>Run a judge</DialogTitle>
          <DialogDescription>
            A model reads past turns and gives each one a score with its reason.
          </DialogDescription>
        </DialogHeader>

        <p
          v-if="evaluators.isError.value || connections.isError.value"
          role="alert"
          class="text-sm text-destructive"
          data-testid="judge-run-load-error"
        >
          Could not load the judges or the connections. Close and try again.
        </p>

        <div class="grid min-w-0 gap-3 sm:grid-cols-2">
          <SelectField
            :model-value="judge"
            :options="judgeOptions"
            label="Judge"
            testid="judge-run-evaluator"
            stacked
            @update:model-value="chooseJudge($event ?? '')"
          />
          <SelectField
            v-model="days"
            :options="WINDOWS"
            label="Turns from"
            testid="judge-run-window"
            stacked
          />
          <SelectField
            v-model="agent"
            :options="agentOptions"
            label="Agent"
            testid="judge-run-agent"
            stacked
          />
          <div class="min-w-0 space-y-1">
            <Label for="judge-run-limit">At most (turns)</Label>
            <Input
              id="judge-run-limit"
              v-model="limitText"
              inputmode="numeric"
              :placeholder="figures ? String(figures.maxTurns) : ''"
              :aria-invalid="limitInvalid"
              data-testid="judge-run-limit"
              @keydown.enter.prevent
            />
          </div>
        </div>
        <label class="flex items-start gap-2 text-sm">
          <Switch
            v-model="onlyUnscored"
            data-testid="judge-run-unscored"
            aria-describedby="judge-run-unscored-hint"
          />
          <span>
            Only turns with no {{ chosen?.field ?? "" }} score yet
            <span
              id="judge-run-unscored-hint"
              class="block text-[13px] text-muted-foreground"
              >A score from a person or an app counts too.</span
            >
          </span>
        </label>

        <p
          v-if="textOff"
          role="alert"
          class="rounded-md border border-destructive/50 p-3 text-sm"
          data-testid="judge-run-text-off"
        >
          This project does not store text, so a judge has nothing to read and
          cannot run. Turn text storage on in the project first.
        </p>
        <p
          v-if="another !== null"
          role="status"
          class="rounded-md border border-border p-3 text-sm"
          data-testid="judge-run-active"
        >
          Another run is queued or running in this environment. Turns it has not
          judged yet can be taken by this run too, and be paid twice.
          <RouterLink
            :to="pathOf(`evals/runs/${encodeURIComponent(another.id)}`)"
            class="text-primary underline-offset-4 hover:underline"
            >See that run</RouterLink
          >
        </p>

        <p
          v-if="defaultNote"
          role="status"
          class="rounded-md border border-border p-3 text-sm [overflow-wrap:anywhere]"
          data-testid="judge-run-default-unused"
        >
          {{ defaultNote }}
        </p>
        <div
          v-if="connections.data.value !== undefined && usable.length === 0"
          class="rounded-md border border-border p-3 text-sm"
          data-testid="judge-run-no-connection"
        >
          <p>
            A judge calls a model with your own API key.
            {{
              needsKey
                ? "The key of the connection of this project cannot be opened any more."
                : "This project has no model connection."
            }}
          </p>
          <p v-if="canConnect" class="mt-1">
            <RouterLink
              :to="settings"
              class="text-primary underline-offset-4 hover:underline"
              data-testid="judge-run-add-connection"
              >{{
                needsKey
                  ? "Replace the key in Evals settings"
                  : "Add a model connection in Evals settings"
              }}</RouterLink
            >
          </p>
          <p v-else class="mt-1 text-muted-foreground">
            Ask an owner or an admin to
            {{ needsKey ? "replace the key" : "add one" }} in Evals settings.
          </p>
        </div>
        <div v-else class="grid min-w-0 gap-3 sm:grid-cols-2">
          <ConnectionModelFields
            :model-value="model"
            :project-id="projectId"
            :connections="usable"
            :connection-id="connectionId"
            testid="judge-run-connection"
            @update:model-value="writeModel"
            @choose="chooseConnection"
          />
        </div>

        <div
          v-if="!textOff"
          role="status"
          class="rounded-md border border-border p-3 text-sm"
          data-testid="judge-run-estimate"
        >
          <p v-if="limitInvalid" class="text-destructive">
            Give a whole number of turns, 1 or more.
          </p>
          <p
            v-else-if="estimate.isError.value"
            class="text-destructive"
            data-testid="judge-run-estimate-error"
          >
            {{
              errorStatus(estimate.error.value) === 409
                ? "That is more turns than a run may take here. Give a lower number."
                : errorMessage(
                    estimate.error.value,
                    "Could not count the turns.",
                  )
            }}
          </p>
          <p v-else-if="figures === undefined" class="text-muted-foreground">
            {{
              judges.length === 0 && evaluators.data.value !== undefined
                ? "No judge can run: the fields of all of them were removed."
                : "Counting turns…"
            }}
          </p>
          <template v-else>
            <p data-testid="judge-run-turns">
              <strong class="font-semibold tabular-nums"
                >{{ about }}{{ formatCount(sent) }}</strong
              >
              {{ sent === 1 ? "turn goes" : "turns go" }} to the model, the
              newest first. {{ formatCount(figures.matching) }}
              {{ figures.matching === 1 ? "turn has" : "turns have" }} activity
              in this window.
            </p>
            <p v-if="leftOut" class="mt-1" data-testid="judge-run-left-out">
              {{ leftOut }}
            </p>
            <p
              v-if="figures.partial"
              class="mt-1 text-muted-foreground"
              data-testid="judge-run-partial"
            >
              This window is large: only its newest 100,000 activity records
              were read, so there can be more turns.
            </p>
            <p v-if="figures.turns === 0" class="mt-1">
              Nothing to judge. Choose a longer window or other filters.
            </p>
            <template v-else>
              <p class="mt-1" data-testid="judge-run-tokens">
                About
                <strong class="font-semibold tabular-nums">{{
                  formatCount(figures.inputTokens)
                }}</strong>
                input tokens. The answers of the model are extra.
              </p>
              <div
                v-if="figures.skipped.length > 0"
                class="mt-1"
                data-testid="judge-run-skipped"
              >
                <p>
                  Left out of the {{ formatCount(figures.turns) }} turns of the
                  run, with no score{{
                    about === ""
                      ? ""
                      : ` (estimated from ${formatCount(figures.examined)} turns)`
                  }}:
                </p>
                <ul class="list-disc pl-5 text-muted-foreground">
                  <li v-for="s in figures.skipped" :key="s.reason">
                    {{ formatCount(s.count) }}: {{ reasonText(s.reason) }}
                  </li>
                </ul>
              </div>
            </template>
          </template>
        </div>

        <p
          v-if="!textOff && connection !== null && chosen !== null"
          class="rounded-md border border-primary/40 bg-accent/40 p-3 text-sm [overflow-wrap:anywhere]"
          data-testid="judge-run-disclosure"
        >
          For each turn, {{ sentBy(chosen.instructions) }} are sent to
          {{ MODEL_PROVIDER_LABELS[connection.provider] }} at
          <span class="font-mono">{{ providerAddress(connection) }}</span>. Your
          own key pays: the provider bills you for these calls.
        </p>

        <p
          v-if="failure"
          role="alert"
          class="text-sm text-destructive"
          data-testid="judge-run-error"
        >
          {{ failure }}
        </p>
        <p
          v-if="started !== null"
          role="alert"
          class="rounded-md border border-destructive/50 p-3 text-sm"
          data-testid="judge-run-started"
        >
          The run may have started.
          <RouterLink
            :to="pathOf(`evals/runs/${encodeURIComponent(started.id)}`)"
            class="text-primary underline-offset-4 hover:underline"
            >See that run</RouterLink
          >. Press the button again only if you want one more run, paid again.
        </p>
        <div
          v-if="runs.isError.value && !launching"
          role="alert"
          class="flex flex-wrap items-center gap-3 rounded-md border border-destructive/50 p-3 text-sm"
          data-testid="judge-run-unread"
        >
          <p>The runs could not be read, so a launch is off.</p>
          <Button
            type="button"
            variant="outline"
            size="sm"
            @click="unread === null ? runs.refetch() : findStarted()"
            >Try again</Button
          >
        </div>
        <div
          v-if="changes.length > 0"
          role="status"
          class="rounded-md border border-destructive/50 p-3 text-sm"
          data-testid="judge-run-changed"
        >
          <p v-for="c in changes" :key="c">{{ c }}</p>
          <p>Read what is sent above, then press the button again.</p>
        </div>
        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            data-testid="judge-run-cancel"
            @click="open = false"
            >Cancel</Button
          >
          <Button
            type="submit"
            :disabled="!ready || launching"
            data-testid="judge-run-launch"
            >{{ launchLabel }}</Button
          >
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>
