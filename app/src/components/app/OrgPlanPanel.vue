<script setup lang="ts">
/** Plan of the active organization, from `GET /api/v1/entitlements`: plan, state, dates, features, limits. */
import { ExternalLink, RefreshCw } from "@lucide/vue";
import { computed } from "vue";
import UsageBar from "@/components/app/UsageBar.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import SettingsRow from "@/components/views/SettingsRow.vue";
import SettingsSection from "@/components/views/SettingsSection.vue";
import { formatDay } from "@/lib/format";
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
  usageState?: "loading" | "error" | "ready";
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

const nf = new Intl.NumberFormat("en-US");
const u = computed(() => props.usage ?? null);
const capped = computed(
  () =>
    u.value !== null &&
    !u.value.metered &&
    u.value.hardCap !== null &&
    u.value.spans >= u.value.hardCap,
);
const overage = computed(() =>
  u.value !== null && u.value.metered && u.value.quota !== null
    ? Math.max(0, u.value.spans - u.value.quota)
    : 0,
);
/** Where the bar is full: the hard cap, else the quota, else (metered over quota) the spans. */
const barScale = computed(() => {
  const v = u.value;
  if (v === null || v.quota === null) return 0;
  if (v.metered) return Math.max(v.spans, v.quota);
  return v.hardCap ?? v.quota;
});
/** Not metered, `warnAt` reached and still below the quota: the early warning. */
const nearCap = computed(() => {
  const v = u.value;
  return (
    v !== null &&
    !v.metered &&
    v.quota !== null &&
    v.warnAt !== null &&
    v.spans >= v.warnAt &&
    v.spans <= v.quota
  );
});
const barTone = computed(() => {
  const v = u.value;
  if (v === null || v.quota === null || v.metered) return "primary";
  if (capped.value) return "destructive";
  return v.spans > v.quota || nearCap.value ? "warning" : "primary";
});
const usageMode = computed(() => {
  if (capped.value) return "capped";
  if (overage.value > 0) return "overage";
  return nearCap.value ? "warn" : "normal";
});
const barLabel = computed(() => {
  const v = u.value;
  if (v === null || v.quota === null) return "";
  return `${nf.format(v.spans)} spans this month · ${v.metered ? "included" : "quota"} ${nf.format(v.quota)}`;
});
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
      <SettingsRow
        label="Spans this month"
        data-testid="org-plan-usage"
        :data-state="usageMode"
      >
        <Skeleton v-if="usageState === 'loading'" class="h-4 w-48" />
        <p
          v-else-if="usageState === 'error' || u === null"
          class="text-sm text-muted-foreground"
        >
          Usage is not available.
          <button
            type="button"
            class="text-primary underline-offset-4 hover:underline"
            data-testid="org-plan-usage-retry"
            @click="emit('retryUsage')"
          >
            Try again
          </button>
        </p>
        <p v-else-if="u.quota === null" class="text-sm text-muted-foreground">
          <span class="font-mono text-foreground">{{
            nf.format(u.spans)
          }}</span>
          spans so far. No span limit.
        </p>
        <div v-else class="flex flex-col gap-1.5">
          <UsageBar
            class="w-full max-w-64"
            :spans="u.spans"
            :scale="barScale"
            :tone="barTone"
            :mark="
              !u.metered && u.hardCap !== null && u.hardCap !== u.quota
                ? u.quota
                : null
            "
            :included="u.metered ? u.quota : null"
            :label="barLabel"
          />
          <p class="flex flex-wrap gap-x-3 text-sm text-muted-foreground">
            <span v-if="u.metered && overage > 0"
              ><span class="font-mono text-foreground">{{
                nf.format(u.spans)
              }}</span>
              spans,
              <span class="font-mono text-foreground">{{
                nf.format(u.quota)
              }}</span>
              included</span
            >
            <span v-else
              ><span class="font-mono text-foreground">{{
                nf.format(u.spans)
              }}</span>
              of
              <span class="font-mono text-foreground">{{
                nf.format(u.metered ? u.quota : (u.hardCap ?? u.quota))
              }}</span>
              {{ u.metered ? "included" : "spans" }}</span
            >
            <span>Resets on {{ formatDay(u.resetsAt) }}</span>
          </p>
          <p
            v-if="capped"
            class="text-sm text-destructive"
            data-testid="org-plan-usage-capped"
          >
            Ingest is paused until {{ formatDay(u.resetsAt) }}.
          </p>
        </div>
      </SettingsRow>
      <SettingsRow
        v-if="u !== null && u.metered && overage > 0"
        label="Overage"
        description="Spans above the included volume this month."
      >
        <p class="text-sm text-muted-foreground">
          <span
            class="font-mono text-foreground"
            data-testid="org-plan-overage"
            >{{ nf.format(overage) }}</span
          >
          spans over the included volume. Billed by the ctxflow hub.
        </p>
      </SettingsRow>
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
