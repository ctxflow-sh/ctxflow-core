<script setup lang="ts">
/** Plan of the active organization, from `GET /api/v1/entitlements`: plan, state, dates, features, limits. */
import { ExternalLink, RefreshCw } from "@lucide/vue";
import { computed } from "vue";
import OrgUsage from "@/components/app/OrgUsage.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import SettingsRow from "@/components/views/SettingsRow.vue";
import SettingsSection from "@/components/views/SettingsSection.vue";
import { STATE_DOT, STATE_LABEL, formatEpochDay } from "@/lib/license-view";
import type {
  InstanceEntitlementsBody as EntitlementsResponse,
  InstanceUsageBody,
} from "@/generated/api/types.gen";

const props = defineProps<{
  entitlements: EntitlementsResponse;
  /** Organization owner: may ask the ctxflow hub for the current cert. */
  canRefresh: boolean;
  busy?: boolean;
  /** Message of the last failed refresh. */
  error?: string | null;
  /** Month usage (`GET /api/v1/usage`); `null` while it loads or when it failed. */
  usage?: InstanceUsageBody | null;
  usageState?: "loading" | "error" | "ready" | "no-organization";
}>();

const emit = defineEmits<{ refresh: []; retryUsage: [] }>();

const license = computed(() => props.entitlements.license);
/** Limits that are not a count of things: the hint "cannot create more" does not apply to them. */
const SETTING_LABELS: Record<string, string> = {
  "spans.warn_percent": "Early warning at, % of the quota",
  "spans.hard_cap_factor": "Hard cap, times the quota",
};
const allLimits = computed(() => Object.entries(props.entitlements.limits));
const limits = computed(() =>
  allLimits.value.filter(([n]) => !(n in SETTING_LABELS)),
);
const settings = computed(() =>
  allLimits.value.filter(([n]) => n in SETTING_LABELS),
);

const state = computed(() => license.value?.state ?? "unlicensed");
/** The plan link: nothing when the license of the instance covers the organization (the admin buys there). */
const planAction = computed(() => {
  if (license.value?.scope === "instance") return null;
  const buy = license.value === null || license.value.state === "expired";
  const href = buy
    ? props.entitlements.purchaseUrl
    : props.entitlements.accountUrl;
  if (!href) return null;
  return buy
    ? ({ kind: "buy", label: "Upgrade", href } as const)
    : ({ kind: "manage", label: "Manage plan", href } as const);
});
/** Where the plan comes from, and what "Upgrade" buys when it shows. */
const planDescription = computed(() => {
  if (license.value?.scope === "instance") {
    return "Covered by the license of this instance.";
  }
  const source = license.value
    ? "Certificate of this organization."
    : "No certificate for this organization.";
  return planAction.value?.kind === "buy"
    ? `${source} Upgrade covers only this organization.`
    : source;
});
</script>

<template>
  <div class="flex flex-col" :data-testid="`org-plan-${state}`">
    <SettingsSection title="Organization plan">
      <template #actions>
        <Badge variant="outline" class="gap-2" data-testid="org-plan-state">
          <span class="size-2 rounded-full" :class="STATE_DOT[state]" />
          {{ STATE_LABEL[state] }}
        </Badge>
      </template>
      <p
        class="border-b border-border px-3.5 py-2 text-sm text-muted-foreground"
      >
        What the active organization may use.
      </p>

      <div
        v-if="license?.state === 'grace'"
        class="border-b border-border px-3.5 py-2"
      >
        <Alert status="warning" data-testid="org-plan-notice">
          <AlertTitle>Plan not renewed</AlertTitle>
          <AlertDescription
            >The paid period ended on {{ formatEpochDay(license.exp) }}. Paid
            features stop soon.</AlertDescription
          >
        </Alert>
      </div>
      <div
        v-else-if="license?.state === 'expired'"
        class="border-b border-border px-3.5 py-2"
      >
        <Alert status="destructive" data-testid="org-plan-notice">
          <AlertTitle>Plan expired</AlertTitle>
          <AlertDescription
            >Paid features are off. Your data and ingest are not
            affected.</AlertDescription
          >
        </Alert>
      </div>

      <SettingsRow label="Plan" :description="planDescription">
        <div class="flex items-center gap-2">
          <span class="font-mono text-sm" data-testid="org-plan-name">{{
            entitlements.plan
          }}</span>
          <Badge v-if="license" variant="soft" data-testid="org-plan-scope">{{
            license.scope === "instance"
              ? "Instance license"
              : "This organization"
          }}</Badge>
          <Button
            v-if="planAction"
            as-child
            size="sm"
            :variant="planAction.kind === 'buy' ? 'default' : 'outline'"
            :data-testid="`org-plan-${planAction.kind}`"
          >
            <a :href="planAction.href" target="_blank" rel="noopener noreferrer"
              >{{ planAction.label }} <ExternalLink
            /></a>
          </Button>
        </div>
      </SettingsRow>
      <template v-if="license">
        <SettingsRow
          :label="
            license.state === 'active' ? 'Current period ends' : 'Period ended'
          "
        >
          <span class="font-mono text-sm" data-testid="org-plan-exp">{{
            formatEpochDay(license.exp)
          }}</span>
        </SettingsRow>
        <SettingsRow label="Subscription ends">
          <span class="font-mono text-sm" data-testid="org-plan-sub-end">{{
            formatEpochDay(license.subEnd)
          }}</span>
        </SettingsRow>
      </template>
      <OrgUsage
        :usage="usage"
        :usage-state="usageState"
        @retry="emit('retryUsage')"
      />
      <SettingsRow label="Features">
        <p
          v-if="entitlements.features.length === 0"
          class="text-sm text-muted-foreground"
          data-testid="org-plan-no-features"
        >
          None.
        </p>
        <ul
          v-else
          class="flex flex-wrap gap-1.5"
          data-testid="org-plan-features"
        >
          <li
            v-for="f in entitlements.features"
            :key="f.name"
            :data-testid="`org-plan-feature-${f.name}`"
          >
            <Badge variant="soft" class="gap-2" :title="f.name"
              >{{ f.label
              }}<span class="font-mono text-[10px] opacity-60">{{
                f.name
              }}</span></Badge
            >
          </li>
        </ul>
      </SettingsRow>
      <SettingsRow
        v-if="limits.length > 0"
        label="Limits"
        description="Over a limit, existing data stays. You cannot create more until you are under it."
      >
        <dl class="flex flex-col gap-1.5 text-sm" data-testid="org-plan-limits">
          <div
            v-for="[name, value] in limits"
            :key="name"
            class="flex justify-between"
            :data-testid="`org-plan-limit-${name}`"
          >
            <dt class="font-mono text-[13px]">{{ name }}</dt>
            <dd class="font-mono text-muted-foreground">{{ value }}</dd>
          </div>
        </dl>
      </SettingsRow>
      <SettingsRow v-if="settings.length > 0" label="Thresholds">
        <dl
          class="flex flex-col gap-1.5 text-sm"
          data-testid="org-plan-settings"
        >
          <div
            v-for="[name, value] in settings"
            :key="name"
            class="flex justify-between gap-4"
            :data-testid="`org-plan-limit-${name}`"
          >
            <dt>{{ SETTING_LABELS[name] }}</dt>
            <dd class="font-mono text-muted-foreground">{{ value }}</dd>
          </div>
        </dl>
      </SettingsRow>
      <SettingsRow
        v-if="canRefresh"
        label="Refresh"
        description="Asks the ctxflow hub for the current certificate of this organization."
      >
        <Button
          variant="outline"
          size="sm"
          :disabled="busy"
          data-testid="org-plan-refresh"
          @click="emit('refresh')"
        >
          <RefreshCw /> Refresh
        </Button>
      </SettingsRow>
    </SettingsSection>

    <div v-if="error" class="border-b border-border px-3.5 py-2">
      <Alert status="destructive" role="alert" data-testid="org-plan-error">
        <AlertTitle>The refresh failed</AlertTitle>
        <AlertDescription>{{ error }}</AlertDescription>
      </Alert>
    </div>
  </div>
</template>
