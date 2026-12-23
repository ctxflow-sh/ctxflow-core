<script setup lang="ts">
/**
 * Launch of a judge run. Before it can be launched the dialog says how many turns, about how many input tokens, what
 * is skipped and why, who pays, and which text goes to which provider. The run sends the filter that was estimated.
 */
import { useMutation, useQuery, useQueryClient } from "@tanstack/vue-query";
import { computed, ref, watch } from "vue";
import { RouterLink, useRouter } from "vue-router";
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
import { errorMessage, errorStatus } from "@/lib/errors";
import { formatCount, providerAddress, reasonText, sentBy } from "@/lib/judges";
import { MODEL_PROVIDER_LABELS } from "@/lib/model-connections";
import { projectPath } from "@/lib/nav";
import {
  createEvaluatorRunMutation,
  listEnvironmentAgentsOptions,
  listEvaluatorRunsQueryKey,
  listEvaluatorsOptions,
  listLlmConnectionsOptions,
} from "@/generated/api/@tanstack/vue-query.gen";
import { estimateEvaluatorRun } from "@/generated/api/sdk.gen";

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
const limit = ref("");
const connectionId = ref("");
const model = ref("");
/** The end of the window, fixed while the dialog is open so that the run takes what was estimated. */
const anchor = ref(0);
const failure = ref("");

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
const connection = computed(
  () => usable.value.find((c) => c.id === connectionId.value) ?? null,
);

const period = computed(() => ({
  from: new Date(anchor.value - Number(days.value) * 86_400_000).toISOString(),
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
        !limitInvalid.value,
      gcTime: 0,
    };
  }),
);
const figures = computed(() =>
  limitInvalid.value ? undefined : estimate.data.value,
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
    limit.value = "";
    model.value = "";
    failure.value = "";
    create.reset();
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
watch(
  usable,
  () => {
    if (connection.value === null)
      connectionId.value = usable.value[0]?.id ?? "";
  },
  { immediate: true },
);

const create = useMutation(createEvaluatorRunMutation());
/** Everything the launch needs is chosen, and what it does is on screen. */
const ready = computed(
  () =>
    chosen.value !== null &&
    connection.value !== null &&
    model.value.trim() !== "" &&
    figures.value !== undefined &&
    figures.value.turns > 0,
);

async function launch(): Promise<void> {
  if (!ready.value || create.isPending.value) return;
  failure.value = "";
  try {
    const run = await create.mutateAsync({
      path: path.value,
      body: {
        evaluatorId: judge.value,
        connectionId: connectionId.value,
        model: model.value.trim(),
        filter: filter.value,
      },
    });
    await queryClient.invalidateQueries({
      queryKey: listEvaluatorRunsQueryKey({ path: path.value }),
    });
    open.value = false;
    await router.push(pathOf(`evals/runs/${encodeURIComponent(run.id)}`));
  } catch (e) {
    failure.value = errorMessage(e, "Could not launch the run.");
  }
}

const judgeOptions = computed(() =>
  judges.value.map((e) => ({ value: e.id, label: e.name })),
);
const connectionOptions = computed(() =>
  usable.value.map((c) => ({
    value: c.id,
    label: `${c.name} (${MODEL_PROVIDER_LABELS[c.provider]})`,
  })),
);
const settings = computed(() => projectPath(props.projectId, "settings/evals"));
</script>

<template>
  <Dialog v-model:open="open">
    <DialogContent
      class="max-h-[90dvh] overflow-y-auto sm:max-w-xl"
      data-testid="judge-run-dialog"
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
            v-model="judge"
            :options="judgeOptions"
            label="Judge"
            testid="judge-run-evaluator"
            stacked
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
              @change="limit = limitText.trim()"
              @keydown.enter.prevent="limit = limitText.trim()"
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

        <div
          v-if="connections.data.value !== undefined && usable.length === 0"
          class="rounded-md border border-border p-3 text-sm"
          data-testid="judge-run-no-connection"
        >
          <p>
            A judge calls a model with your own API key, and this project has no
            model connection that works.
          </p>
          <p v-if="canConnect" class="mt-1">
            <RouterLink
              :to="settings"
              class="text-primary underline-offset-4 hover:underline"
              data-testid="judge-run-add-connection"
              >Add a model connection in Evals settings</RouterLink
            >
          </p>
          <p v-else class="mt-1 text-muted-foreground">
            Ask an owner or an admin to add one in Evals settings.
          </p>
        </div>
        <div v-else class="grid min-w-0 gap-3 sm:grid-cols-2">
          <SelectField
            v-model="connectionId"
            :options="connectionOptions"
            label="Model connection"
            testid="judge-run-connection"
            stacked
          />
          <div class="min-w-0 space-y-1">
            <Label for="judge-run-model">Model</Label>
            <Input
              id="judge-run-model"
              v-model="model"
              maxlength="200"
              autocomplete="off"
              spellcheck="false"
              class="font-mono"
              placeholder="Name your provider gives it"
              data-testid="judge-run-model"
            />
          </div>
        </div>

        <div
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
              <strong class="font-semibold tabular-nums">{{
                formatCount(figures.turns)
              }}</strong>
              {{ figures.turns === 1 ? "turn" : "turns" }} in the run, the
              newest first. {{ formatCount(figures.matching) }}
              {{ figures.matching === 1 ? "turn has" : "turns have" }} activity
              in this window.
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
                  Skipped and never sent{{
                    figures.examined < figures.turns
                      ? ` (estimated from ${formatCount(figures.examined)} turns)`
                      : ""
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
          v-if="connection !== null && chosen !== null"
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
            :disabled="!ready || create.isPending.value"
            data-testid="judge-run-launch"
            >{{
              figures && figures.turns > 0
                ? `Run on ${formatCount(figures.turns)} ${figures.turns === 1 ? "turn" : "turns"}`
                : "Run"
            }}</Button
          >
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>
</template>
