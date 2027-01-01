<script setup lang="ts">
/**
 * Alerts of a project: its rules, their episodes and the channels they send to, one tab each. The environment filter,
 * and the rule whose sheet is open (`rule`), are in the address.
 */
import { Plus } from "@lucide/vue";
import { createReusableTemplate, useMediaQuery, useTitle } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { useRoute, useRouter } from "vue-router";
import ChannelsTab from "@/components/alerts/ChannelsTab.vue";
import HistoryTab from "@/components/alerts/HistoryTab.vue";
import RuleDialog from "@/components/alerts/RuleDialog.vue";
import RuleSheet from "@/components/alerts/RuleSheet.vue";
import RulesTable from "@/components/alerts/RulesTable.vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import EdgePage from "@/components/app/EdgePage.vue";
import FeatureGate from "@/components/app/FeatureGate.vue";
import QueryState from "@/components/app/QueryState.vue";
import RowsSkeleton from "@/components/app/RowsSkeleton.vue";
import { Button } from "@/components/ui/button";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip";
import LinkTabs from "@/components/views/LinkTabs.vue";
import SelectField from "@/components/views/SelectField.vue";
import Toolbar from "@/components/views/Toolbar.vue";
import ViewError from "@/components/views/ViewError.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import { useAlertActions, type Silence } from "@/composables/useAlertActions";
import {
  RULES_LIMIT,
  useAlertChannels,
  useAlertMetrics,
  useAlertRules,
  useRuleQuota,
} from "@/composables/useAlertData";
import { useAlertEnvironment } from "@/composables/useAlertEnvironment";
import { useClientNow } from "@/composables/useClientNow";
import { useOrgRole } from "@/composables/useOrgRole";
import { useQueryParam } from "@/composables/useQueryParam";
import type { AlertsRuleBody as Rule } from "@/generated/api/types.gen";
import {
  ALERTS_TABS,
  ALL_ENVIRONMENTS,
  alertsPath,
  type AlertsTab,
} from "@/lib/alerts";
import { ApiError, errorMessage, limitMax } from "@/lib/errors";
import { showNotice, type Notice } from "@/lib/notice";
import { omitParams } from "@/lib/route-query";

const route = useRoute();
const router = useRouter();
const param = useQueryParam();
const projectId = String(route.params.id);
useTitle("Alerts · ctxflow");

const tab = computed<AlertsTab>(
  () => ALERTS_TABS.find((t) => t.id === route.params.tab)?.id ?? "rules",
);
const scope = useAlertEnvironment(projectId);
const tabs = computed(() =>
  ALERTS_TABS.map((t) => ({
    ...t,
    to: {
      path: alertsPath(projectId, t.id),
      query:
        scope.filter.value === "" ? {} : { environment: scope.filter.value },
    },
  })),
);

const { can, failed, load } = useOrgRole();
const canSilence = computed(() => can({ alertRule: ["silence"] }));
const canConfigure = computed(() => can({ alertRule: ["configure"] }));
const canManageLicense = computed(() => can({ organization: ["update"] }));
const now = useClientNow(10_000);
const isMd = useMediaQuery("(min-width: 768px)");
/* In the toolbar from `md`; below it, in a row of their own where nothing is cut off. */
const [DefineFilters, ReuseFilters] = createReusableTemplate();
const [DefineActions, ReuseActions] = createReusableTemplate();

const rules = useAlertRules(projectId, scope.environmentId, scope.ready);
/** Every environment: history names the rules of all of them, and a channel counts its users. */
const allRules = useAlertRules(projectId, undefined);
const metrics = useAlertMetrics(projectId);
const channels = useAlertChannels(projectId);
const metricList = computed(() => metrics.data.value ?? []);
const channelList = computed(() => channels.data.value ?? []);
const ruleList = computed(() => rules.data.value ?? []);

const allEnvironments = computed(() => scope.filter.value === ALL_ENVIRONMENTS);
const environmentColumn = computed(() =>
  allEnvironments.value ? scope.nameOf : null,
);
const environmentOptions = computed(() => [
  ...scope.environments.value.map((e) => ({ value: e.id, label: e.name })),
  { value: ALL_ENVIRONMENTS, label: "All environments" },
]);
const environmentModel = computed({
  get: () => scope.filter.value,
  set: (v: string) => void scope.select(v),
});
const ruleFilter = computed({
  get: () => param("episodesOf"),
  set: (id: string) =>
    void router.replace({
      query: {
        ...omitParams(route.query, (k) => k === "episodesOf"),
        ...(id === "" ? {} : { episodesOf: id }),
      },
    }),
});
const ruleOptions = computed(() => [
  { value: "", label: "All rules" },
  ...(allRules.data.value ?? [])
    .filter(
      (r) =>
        scope.environmentId.value === undefined ||
        r.environmentId === scope.environmentId.value,
    )
    .map((r) => ({ value: r.id, label: r.name })),
]);

/* The sheet of one rule, in the address so that a notice can link to it. */
const openId = computed(() => param("rule"));
function openRule(id: string): void {
  sheetNotice.value = null;
  void router.push({ query: { ...route.query, rule: id } });
}
function closeRule(): void {
  void router.replace({
    query: omitParams(route.query, (k) => k === "rule"),
  });
}
const sheetNotice = ref<Notice | null>(null);
/** The failure of the last action on a rule, shown where it was asked for. */
const actionError = ref("");
watch(openId, () => {
  sheetNotice.value = null;
  actionError.value = "";
});

/* The limit of the organization. */
const quota = useRuleQuota();
const refused = ref<unknown>(null);
const limitError = computed(() => {
  if (refused.value !== null) return refused.value;
  if (!quota.reached.value) return null;
  return new ApiError("LIMIT_EXCEEDED", {
    status: 409,
    data: { code: "limit_reached", limit: RULES_LIMIT, max: quota.max.value },
  });
});
/** The limit the server named when it refused, else the one of the license. */
const ruleMax = computed(() => limitMax(limitError.value) ?? quota.max.value);
const limitText = computed(() => {
  return {
    title: "Alert rule limit reached",
    detail: `Your plan allows ${ruleMax.value} alert rules in the organization. The rules you have keep running; delete one to add another.`,
  };
});
const quotaText = computed(() =>
  quota.max.value === null || quota.count.value === null
    ? ""
    : `${quota.count.value} of ${quota.max.value} rules in the organization`,
);
const limitReason = computed(() =>
  limitError.value === null
    ? ""
    : `Your plan allows ${ruleMax.value} alert rules in the organization. Delete one to add another.`,
);
// Once a rule goes, a refusal no longer holds.
watch(
  () => quota.count.value,
  () => (refused.value = null),
);

/* Create and edit. */
const dialogOpen = ref(false);
const editing = ref<Rule | null>(null);
const canOpenDialog = computed(
  () => metricList.value.length > 0 && scope.environments.value.length > 0,
);
function openDialog(rule: Rule | null): void {
  if (rule === null && limitError.value !== null) return;
  editing.value = rule;
  dialogOpen.value = true;
}
const newRuleEnvironment = computed(
  () => scope.environmentId.value ?? scope.fallback.value,
);
function show(notice: Notice): void {
  if (openId.value === "") showNotice(notice, route.path);
  else sheetNotice.value = notice;
}

/* Actions on a rule. */
const actions = useAlertActions(projectId);
async function run(action: () => Promise<Notice>): Promise<void> {
  const sheet = openId.value;
  actionError.value = "";
  sheetNotice.value = null;
  try {
    show(await action());
  } catch (e) {
    // The sheet of another rule does not get the failure of this one.
    if (openId.value === sheet)
      actionError.value = errorMessage(e, "Could not change the rule.");
  }
}
const silence = (rule: Rule, value: Silence) =>
  run(() => actions.silence(rule, value));
const toggle = (rule: Rule) => run(() => actions.toggle(rule));

const removing = ref<Rule | null>(null);
const removeError = ref("");
const removeOpen = computed({
  get: () => removing.value !== null,
  set: (open) => {
    if (!open) removing.value = null;
  },
});
function askDelete(rule: Rule): void {
  removeError.value = "";
  removing.value = rule;
}
async function confirmDelete(): Promise<void> {
  const rule = removing.value;
  if (rule === null) return;
  removeError.value = "";
  try {
    const notice = await actions.destroy(rule);
    removing.value = null;
    if (openId.value === rule.id) closeRule();
    showNotice(notice, route.path);
  } catch (e) {
    removeError.value = errorMessage(e, "Could not delete the rule.");
  }
}

const emptyTitle = computed(() =>
  allEnvironments.value
    ? "No rules yet"
    : `No rules in ${scope.nameOf(scope.filter.value)} yet`,
);
</script>

<template>
  <EdgePage data-testid="alerts-page">
    <ViewHeader title="Alerts" testid="alerts-title" />
    <DefineFilters>
      <SelectField
        v-model="environmentModel"
        label="Environment"
        :options="environmentOptions"
        testid="alerts-environment-filter"
      />
      <SelectField
        v-if="tab === 'history'"
        v-model="ruleFilter"
        label="Rule"
        :options="ruleOptions"
        testid="alerts-rule-filter"
      />
    </DefineFilters>
    <DefineActions>
      <span
        v-if="quotaText"
        :class="[
          'font-mono text-xs whitespace-nowrap',
          limitError === null ? 'text-muted-foreground' : 'text-warning',
        ]"
        data-testid="alert-rules-count"
        >{{ quotaText }}</span
      >
      <template v-if="canConfigure">
        <Tooltip v-if="limitError !== null">
          <TooltipTrigger as-child>
            <Button
              size="sm"
              aria-disabled="true"
              class="aria-disabled:opacity-50"
              aria-describedby="alert-limit-reason"
              data-testid="alert-rule-new"
              ><Plus />New rule</Button
            >
          </TooltipTrigger>
          <TooltipContent>{{ limitReason }}</TooltipContent>
        </Tooltip>
        <Button
          v-else
          size="sm"
          :disabled="!canOpenDialog"
          data-testid="alert-rule-new"
          @click="openDialog(null)"
          ><Plus />New rule</Button
        >
        <span id="alert-limit-reason" class="sr-only">{{ limitReason }}</span>
      </template>
    </DefineActions>
    <Toolbar>
      <template #leading>
        <LinkTabs
          :tabs="tabs"
          :current="tab"
          label="Alerts"
          testid="alerts-tabs"
          item-testid="alerts-tab-"
        />
        <ReuseFilters v-if="isMd && tab !== 'channels'" />
      </template>
      <template v-if="isMd && tab === 'rules'" #trailing>
        <ReuseActions />
      </template>
    </Toolbar>
    <div
      v-if="!isMd && tab !== 'channels'"
      class="flex flex-wrap items-center justify-between gap-2 border-b border-border px-3 py-2"
    >
      <ReuseFilters />
      <ReuseActions v-if="tab === 'rules'" />
    </div>
    <ViewError v-if="failed" class="m-4" what="your role" @retry="load" />

    <template v-if="tab === 'rules'">
      <div v-if="limitError !== null" class="border-b border-border p-4">
        <FeatureGate
          :error="limitError"
          :limit-text="limitText"
          :can-manage="canManageLicense"
          @open="router.push('/license')"
        />
      </div>
      <p
        v-if="actionError && openId === ''"
        role="alert"
        class="border-b border-border px-3.5 py-2 text-sm text-destructive"
        data-testid="alert-action-error"
      >
        {{ actionError }}
      </p>
      <p
        class="border-b border-border px-3.5 py-2 text-sm text-muted-foreground"
      >
        A rule watches one metric of an environment and notifies its channels
        when the value crosses the threshold. Rules with a window up to 1 hour
        are checked every minute.
      </p>
      <QueryState
        :pending="rules.isPending.value"
        :error="rules.error.value ?? scope.error.value"
        @retry="
          rules.refetch();
          scope.reload();
        "
      >
        <template #loading>
          <RowsSkeleton :rows="4" height="h-12" />
        </template>
        <div
          v-if="ruleList.length === 0"
          class="flex flex-col items-center gap-3 px-6 py-12 text-center"
          data-testid="alert-rules-empty"
        >
          <h2 class="text-lg font-semibold">{{ emptyTitle }}</h2>
          <p class="max-w-md text-sm text-muted-foreground">
            Create a rule to be told when answers slow down, tools fail or
            nothing arrives. The preview shows how the last 24 hours would have
            looked.
          </p>
          <Button
            v-if="canConfigure && limitError === null"
            :disabled="!canOpenDialog"
            @click="openDialog(null)"
            >Create your first rule</Button
          >
        </div>
        <RulesTable
          v-else
          :rules="ruleList"
          :metrics="metricList"
          :channels="channelList"
          :environment-name="environmentColumn"
          :now="now"
          :can-silence="canSilence"
          :can-configure="canConfigure"
          :busy="actions.busy.value"
          @open="openRule($event.id)"
          @silence="silence"
          @edit="openDialog"
          @toggle="toggle"
          @delete="askDelete"
        />
      </QueryState>
    </template>

    <HistoryTab
      v-else-if="tab === 'history' && scope.ready.value"
      :project-id="projectId"
      :environment-id="scope.environmentId.value"
      :rule-id="ruleFilter"
      :rules="allRules.data.value ?? []"
      :metrics="metricList"
      :channels="channelList"
      :environment-name="environmentColumn"
      :now="now"
      @open="openRule"
    />

    <ChannelsTab
      v-else-if="tab === 'channels'"
      :project-id="projectId"
      :rules="allRules.data.value ?? []"
      :can-configure="canConfigure"
      :now="now"
    />

    <RuleSheet
      v-if="openId !== ''"
      :key="openId"
      :project-id="projectId"
      :rule-id="openId"
      :metrics="metricList"
      :channels="channelList"
      :environment-name="scope.nameOf"
      :now="now"
      :can-silence="canSilence"
      :can-configure="canConfigure"
      :busy="actions.busy.value"
      :notice="sheetNotice"
      :error="actionError"
      @silence="silence"
      @edit="openDialog"
      @toggle="toggle"
      @delete="askDelete"
      @close="closeRule"
    />

    <!-- Both dialogs mount on opening: a dialog that mounted before the sheet would open under it. -->
    <RuleDialog
      v-if="dialogOpen"
      v-model:open="dialogOpen"
      :project-id="projectId"
      :rule="editing"
      :environments="scope.environments.value"
      :environment-id="newRuleEnvironment"
      :metrics="metricList"
      :channels="channelList"
      @saved="show"
      @limit="refused = $event"
    />

    <ConfirmDialog
      v-if="removing !== null"
      v-model:open="removeOpen"
      :title="`Delete “${removing?.name ?? ''}”?`"
      description="Its episodes are deleted with it and no more notices are sent."
      confirm-label="Delete rule"
      :loading="actions.busy.value"
      @confirm="confirmDelete"
    >
      <p v-if="removeError" role="alert" class="text-destructive">
        {{ removeError }}
      </p>
    </ConfirmDialog>
  </EdgePage>
</template>
