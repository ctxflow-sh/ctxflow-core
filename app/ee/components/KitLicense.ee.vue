<script setup lang="ts">
// SPDX-License-Identifier: LicenseRef-ctxflow-SUL
/** Static design of the 0.6.0 license screens for the UI kit, with fake data. */
import CloudPlanPanel from "./CloudPlanPanel.ee.vue";
import FeatureGate from "./FeatureGate.ee.vue";
import LicenseActivate from "./LicenseActivate.ee.vue";
import LicenseBanner from "./LicenseBanner.ee.vue";
import LicensePanel from "./LicensePanel.ee.vue";
import type { ActivationState, LicenseView, LimitUsage } from "../license-view";

const INSTANCE_ID = "inst_7f3a9c21e0b4";
const FEATURES = [
  "example_feature_a",
  "example_feature_b",
  "example_feature_c",
];

const panels: { label: string; license: LicenseView }[] = [
  { label: "Community", license: { state: "community", features: [] } },
  {
    label: "Active",
    license: {
      state: "active",
      plan: "Team",
      features: FEATURES,
      exp: "2027-01-04",
      subEnd: "2027-12-05",
      lastRenewal: "2 days ago",
    },
  },
  {
    label: "Active · subscription ends in under 30 days",
    license: {
      state: "active",
      plan: "Team",
      features: FEATURES,
      exp: "2027-01-04",
      subEnd: "2027-01-20",
      lastRenewal: "2 days ago",
      subEndSoon: true,
    },
  },
  {
    label: "Grace",
    license: {
      state: "grace",
      plan: "Team",
      features: FEATURES,
      exp: "2027-01-18",
      subEnd: "2027-12-05",
      lastRenewal: "9 days ago",
    },
  },
  {
    label: "Expired",
    license: {
      state: "expired",
      plan: "Team",
      features: FEATURES,
      exp: "2027-01-18",
      subEnd: "2027-12-05",
      lastRenewal: "23 days ago",
    },
  },
];

const activations: ActivationState[] = [
  "loading",
  "success",
  "invalid",
  "full",
  "cancelled",
  "network",
];

const cloudLimits: LimitUsage[] = [
  { name: "example_limit_a", used: 42, limit: 100 },
  { name: "example_limit_b", used: 9, limit: 10 },
  { name: "example_limit_c", used: 3, limit: null },
];
</script>

<template>
  <div class="flex flex-col gap-12">
    <div>
      <h3 class="mb-1 text-base font-semibold">License page · self-hosted</h3>
      <p class="mb-5 text-sm text-muted-foreground">
        One page, five states. The server resolves the state; the UI shows it.
        The instance id is always visible.
      </p>
      <div class="flex flex-col gap-10">
        <div v-for="p in panels" :key="p.label">
          <p class="mb-3 font-mono text-[11px] text-muted-foreground uppercase">
            {{ p.label }}
          </p>
          <div class="rounded-xl border border-dashed border-border p-6">
            <LicensePanel :license="p.license" :instance-id="INSTANCE_ID" />
          </div>
        </div>
      </div>
    </div>

    <div>
      <h3 class="mb-1 text-base font-semibold">
        Activation · /license/activate#token=…
      </h3>
      <p class="mb-5 text-sm text-muted-foreground">
        Reads the token from the fragment and calls activate. Errors: 401, 409,
        410 and network.
      </p>
      <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <div v-for="s in activations" :key="s" class="flex flex-col gap-2">
          <p class="font-mono text-[11px] text-muted-foreground uppercase">
            {{ s }}
          </p>
          <LicenseActivate :state="s" plan="Team" />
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
        <LicenseBanner kind="sub_end" date="2027-01-20" />
        <LicenseBanner kind="grace" date="2027-01-18" />
        <LicenseBanner kind="expired" date="2027-01-18" />
      </div>
    </div>

    <div>
      <h3 class="mb-1 text-base font-semibold">
        403 feature_not_licensed · paid area
      </h3>
      <p class="mb-5 text-sm text-muted-foreground">
        Generic: takes the feature name. The button shows to admins only.
      </p>
      <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <FeatureGate feature="Example feature" can-manage />
        <FeatureGate feature="Example feature" />
      </div>
    </div>

    <div>
      <h3 class="mb-1 text-base font-semibold">Cloud mode</h3>
      <p class="mb-5 text-sm text-muted-foreground">
        The same route shows the org plan and usage against its limits. No
        instance id, no key form.
      </p>
      <CloudPlanPanel
        plan="Team"
        period-end="2027-01-04"
        :limits="cloudLimits"
      />
    </div>
  </div>
</template>
