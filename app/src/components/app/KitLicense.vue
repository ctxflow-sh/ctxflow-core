<script setup lang="ts">
/** Static design of the license screens for the UI kit, with fake data. */
import { ApiError } from "@/lib/errors";
import FeatureGate from "@/components/app/FeatureGate.vue";
import LicenseActivate from "@/components/app/LicenseActivate.vue";
import LicenseBanner from "@/components/app/LicenseBanner.vue";
import LicensePanel from "@/components/app/LicensePanel.vue";
import OrgPlanPanel from "@/components/app/OrgPlanPanel.vue";
import type { ActivationState } from "@/lib/license-view";
import type {
  InstanceEntitlementsBody as EntitlementsResponse,
  InstanceUsageBody,
  LicenseStatusBody as LicenseStatus,
} from "@/generated/api/types.gen";

const LABELS: Record<string, string> = {
  example_feature_a: "Example feature A",
  example_feature_b: "Example feature B",
};
const FEATURES = Object.keys(LABELS);
const DAY = 86_400;
/** Fixed instant (Unix seconds) the fixture dates are relative to. */
const FIXTURE_EPOCH = 1_798_000_000;

/** Example account link; the real one comes from the server. */
const BUY_URL = "https://license.example.test/account/buy";
const ORG_BUY_URL =
  "https://license.example.test/account/buy/org?instance_id=inst_7f3a9c21e0b4&org_id=org_1&instance_url=https%3A%2F%2Fctx.example.test";
const ACCOUNT_URL = "https://license.example.test/account";

/** Month usage shown under every organization plan of the kit. */
const usage: InstanceUsageBody = {
  month: "2026-12",
  spans: 310_000,
  quota: 1_000_000,
  hardCap: 5_000_000,
  metered: false,
  warnAt: 800_000,
  resetsAt: "2027-01-01T00:00:00Z",
  exports: { used: 0, limit: null, resetsAt: "2026-12-06T00:00:00Z" },
};

const base: LicenseStatus = {
  state: "unlicensed",
  instanceId: "inst_7f3a9c21e0b4",
  plan: null,
  features: [],
  exp: null,
  subEnd: null,
  subEndWarning: false,
  lastRenewedAt: null,
  clockSkewSeconds: null,
  clockSkewWarning: false,
  keyFromEnv: false,
  purchaseUrl: BUY_URL,
  accountUrl: ACCOUNT_URL,
};
const licensed: LicenseStatus = {
  ...base,
  state: "active",
  plan: "plan_a",
  features: FEATURES,
  exp: FIXTURE_EPOCH + 20 * DAY,
  subEnd: FIXTURE_EPOCH + 300 * DAY,
  lastRenewedAt: FIXTURE_EPOCH - 2 * DAY,
};

const panels: { label: string; status: LicenseStatus }[] = [
  { label: "Not licensed", status: base },
  { label: "Active", status: licensed },
  {
    label: "Active · subscription ends in under 30 days",
    status: {
      ...licensed,
      subEnd: FIXTURE_EPOCH + 25 * DAY,
      subEndWarning: true,
    },
  },
  {
    label: "Grace",
    status: { ...licensed, state: "grace", exp: FIXTURE_EPOCH - 3 * DAY },
  },
  {
    label: "Expired",
    status: { ...licensed, state: "expired", exp: FIXTURE_EPOCH - 30 * DAY },
  },
  {
    label: "Key set by the environment",
    status: { ...base, keyFromEnv: true },
  },
];

const activations: ActivationState[] = [
  "loading",
  "confirm",
  "success",
  "invalid",
  "full",
  "cancelled",
  "network",
  "forbidden",
];

/** The error a failed API call gives for a refusal with this `data`. */
const refused = (status: number, data: Record<string, unknown>) =>
  new ApiError("REFUSED", { status, data });

const gates: { label: string; error: unknown; canManage: boolean }[] = [
  {
    label: "feature_not_licensed · admin",
    error: refused(403, {
      code: "feature_not_licensed",
      feature: "example_feature_a",
    }),
    canManage: true,
  },
  {
    label: "feature_not_licensed · member",
    error: refused(403, {
      code: "feature_not_licensed",
      feature: "example_feature_a",
    }),
    canManage: false,
  },
  {
    label: "limit_reached · admin",
    error: refused(409, {
      code: "limit_reached",
      limit: "export.per_day",
      max: 3,
    }),
    canManage: true,
  },
];

const orgFeatures = FEATURES.map((name) => ({
  name,
  label: LABELS[name] ?? name,
}));
const orgPlans: {
  label: string;
  entitlements: EntitlementsResponse;
  canRefresh: boolean;
}[] = [
  {
    label: "Free · owner",
    entitlements: {
      plan: "free",
      features: [],
      limits: {},
      license: null,
      licenseSource: true,
      purchaseUrl: ORG_BUY_URL,
      accountUrl: ACCOUNT_URL,
    },
    canRefresh: true,
  },
  {
    label: "Org cert active · owner",
    entitlements: {
      plan: "plan_a",
      features: orgFeatures,
      limits: { "spans.per_month": 10000, "export.per_day": 3 },
      license: {
        scope: "org",
        plan: "plan_a",
        state: "active",
        exp: FIXTURE_EPOCH + 20 * DAY,
        subEnd: FIXTURE_EPOCH + 300 * DAY,
      },
      licenseSource: true,
      purchaseUrl: ORG_BUY_URL,
      accountUrl: ACCOUNT_URL,
    },
    canRefresh: true,
  },
  {
    label: "Org cert active · member",
    entitlements: {
      plan: "plan_a",
      features: orgFeatures,
      limits: { "spans.per_month": 10000 },
      license: {
        scope: "org",
        plan: "plan_a",
        state: "active",
        exp: FIXTURE_EPOCH + 20 * DAY,
        subEnd: FIXTURE_EPOCH + 300 * DAY,
      },
      licenseSource: true,
      purchaseUrl: null,
      accountUrl: null,
    },
    canRefresh: false,
  },
  {
    label: "Org cert in grace · owner",
    entitlements: {
      plan: "plan_a",
      features: orgFeatures,
      limits: {},
      license: {
        scope: "org",
        plan: "plan_a",
        state: "grace",
        exp: FIXTURE_EPOCH - 3 * DAY,
        subEnd: FIXTURE_EPOCH + 300 * DAY,
      },
      licenseSource: true,
      purchaseUrl: ORG_BUY_URL,
      accountUrl: ACCOUNT_URL,
    },
    canRefresh: true,
  },
  {
    label: "Org cert expired · owner",
    entitlements: {
      plan: "free",
      features: [],
      limits: {},
      license: {
        scope: "org",
        plan: "plan_a",
        state: "expired",
        exp: FIXTURE_EPOCH - 30 * DAY,
        subEnd: FIXTURE_EPOCH + 300 * DAY,
      },
      licenseSource: true,
      purchaseUrl: ORG_BUY_URL,
      accountUrl: ACCOUNT_URL,
    },
    canRefresh: true,
  },
  {
    label: "Covered by the instance license · member",
    entitlements: {
      plan: "plan_a",
      features: orgFeatures,
      limits: {},
      license: {
        scope: "instance",
        plan: "plan_a",
        state: "active",
        exp: FIXTURE_EPOCH + 20 * DAY,
        subEnd: FIXTURE_EPOCH + 300 * DAY,
      },
      licenseSource: true,
      purchaseUrl: null,
      accountUrl: null,
    },
    canRefresh: false,
  },
];
</script>

<template>
  <div class="flex flex-col gap-12">
    <div>
      <h3 class="mb-1 text-base font-semibold">License page · self-hosted</h3>
      <p class="mb-5 text-sm text-muted-foreground">
        One page, five states and the key set by the environment. The server
        resolves the state; the UI shows it. The instance id is always visible.
      </p>
      <div class="flex flex-col gap-10">
        <div v-for="p in panels" :key="p.label">
          <p class="mb-3 font-mono text-[11px] text-muted-foreground uppercase">
            {{ p.label }}
          </p>
          <div class="rounded-xl border border-dashed border-border p-6">
            <LicensePanel :status="p.status" :feature-labels="LABELS" />
          </div>
        </div>
      </div>
    </div>

    <div>
      <h3 class="mb-1 text-base font-semibold">
        Activation · /license/activate#token=…
      </h3>
      <p class="mb-5 text-sm text-muted-foreground">
        Reads the token from the fragment, asks for confirmation, then calls
        activate. Errors: 401, 409, 410 and network.
      </p>
      <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <div v-for="s in activations" :key="s" class="flex flex-col gap-2">
          <p class="font-mono text-[11px] text-muted-foreground uppercase">
            {{ s }}
          </p>
          <LicenseActivate
            :state="s"
            plan="plan_a"
            :current="{ state: 'active', plan: 'plan_b', exp: 1798761600 }"
          />
        </div>
      </div>
    </div>

    <div>
      <h3 class="mb-1 text-base font-semibold">App-wide banner</h3>
      <p class="mb-5 text-sm text-muted-foreground">
        Above the content, on every page. Only instance admins see it. Members
        see nothing; paid areas show the empty state below.
      </p>
      <div class="flex flex-col gap-4">
        <LicenseBanner kind="sub_end" date="20 Jan 2027" />
        <LicenseBanner kind="grace" date="18 Jan 2027" />
        <LicenseBanner kind="expired" date="18 Jan 2027" />
      </div>
    </div>

    <div>
      <h3 class="mb-1 text-base font-semibold">
        Refused request · 403 feature_not_licensed, 409 limit_reached
      </h3>
      <p class="mb-5 text-sm text-muted-foreground">
        Generic: takes the reason the server gave. The button shows to admins
        only.
      </p>
      <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <div v-for="g in gates" :key="g.label" class="flex flex-col gap-2">
          <p class="font-mono text-[11px] text-muted-foreground uppercase">
            {{ g.label }}
          </p>
          <FeatureGate
            :error="g.error"
            :feature-labels="LABELS"
            :can-manage="g.canManage"
          />
        </div>
      </div>
    </div>

    <div>
      <h3 class="mb-1 text-base font-semibold">Organization plan</h3>
      <p class="mb-5 text-sm text-muted-foreground">
        From the entitlements of the active organization. Only owners can
        refresh. There is no billing here.
      </p>
      <div class="flex flex-col gap-10">
        <div v-for="o in orgPlans" :key="o.label">
          <p class="mb-3 font-mono text-[11px] text-muted-foreground uppercase">
            {{ o.label }}
          </p>
          <div class="rounded-xl border border-dashed border-border p-6">
            <OrgPlanPanel
              :entitlements="o.entitlements"
              :can-refresh="o.canRefresh"
              :usage="usage"
              usage-state="ready"
            />
          </div>
        </div>
      </div>
    </div>
  </div>
</template>
