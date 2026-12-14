<script setup lang="ts">
/** Showcase of the "Cuenta y datos (0.4.0)" components with mock data, for `/ui-kit`. */
import { computed, ref } from "vue";
import AccountSettings from "@/components/app/AccountSettings.vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import DangerZone from "@/components/app/DangerZone.vue";
import EndUserData from "@/components/app/EndUserData.vue";
import ImpactSummary from "@/components/app/ImpactSummary.vue";
import LedgerRetention from "@/components/app/LedgerRetention.vue";
import MembersTable from "@/components/app/MembersTable.vue";
import OrgSettings from "@/components/app/OrgSettings.vue";
import ProjectExport from "@/components/app/ProjectExport.vue";
import TwoFactorSettings from "@/components/app/TwoFactorSettings.vue";
import VolumeBanner from "@/components/app/VolumeBanner.vue";
import TwoFactorStep from "@/components/auth/TwoFactorStep.vue";
import { Button } from "@/components/ui/button";
import type {
  DeleteImpact,
  EndUserCounts,
  MemberRow,
} from "@/lib/account-data";
import type { SharedData } from "#shared/end-user-erasure";
import type { QuotaUsage } from "#shared/limits";

/** Fixed clock so "2 min ago" is the same on every render. */
const NOW = Date.parse("2026-12-05T12:00:00Z");

/** Organization delete: the only scope where members lose access. */
const orgImpact: DeleteImpact = {
  membersLosingAccess: { owner: 1, viewer: 3, admin: 1 },
  projects: 2,
  environments: 5,
  spans: 1_284_310,
  activeApiKeys: 4,
  lastIngestAt: "2026-12-05T11:58:00Z",
};
/** Project delete: its own environments, spans and keys; no access loss. */
const impact: DeleteImpact = {
  projects: 1,
  environments: 3,
  spans: 912_040,
  activeApiKeys: 3,
  lastIngestAt: "2026-12-05T11:58:00Z",
};
const envImpact: DeleteImpact = {
  projects: null,
  environments: null,
  spans: 48_200,
  activeApiKeys: 1,
  lastIngestAt: "2026-12-05T11:58:00Z",
};
const accountImpact: DeleteImpact = {
  projects: 1,
  environments: 2,
  spans: 9_120,
  activeApiKeys: 2,
  lastIngestAt: null,
  alsoDeletesOrganizations: ["Personal"],
  membersLosingAccess: {},
};

const members: MemberRow[] = [
  { id: "m1", userId: "u1", email: "ana@acme.io", role: "owner" },
  { id: "m2", userId: "u2", email: "luis@acme.io", role: "admin" },
  { id: "m3", userId: "u3", email: "marta@acme.io", role: "member" },
  { id: "m4", userId: "u4", email: "pau@acme.io", role: "viewer" },
];
const twoOwners: MemberRow[] = [
  { id: "m1", userId: "u1", email: "ana@acme.io", role: "owner" },
  { id: "m2", userId: "u2", email: "luis@acme.io", role: "owner" },
  { id: "m3", userId: "u3", email: "marta@acme.io", role: "viewer" },
];

const noShared = {
  users: [],
  usersMore: 0,
  unresolvedTurns: 0,
  partial: false,
};

const found: {
  userId: string;
  rows: EndUserCounts[];
  shared: SharedData;
} = {
  userId: "user_8f3a21",
  shared: noShared,
  rows: [
    {
      environment: "production",
      traces: 42,
      spans: 618,
      conversations: 9,
      turns: 57,
    },
    {
      environment: "staging",
      traces: 3,
      spans: 40,
      conversations: 1,
      turns: 3,
    },
  ],
};

const overQuota: QuotaUsage = {
  month: "2026-12",
  spans: 1_240_000,
  quota: 1_000_000,
  hardCap: 5_000_000,
  resetsAt: "2027-01-01T00:00:00Z",
  exports: { used: 0, limit: null, resetsAt: "2026-12-06T00:00:00Z" },
};
const overCap: QuotaUsage = { ...overQuota, spans: 5_000_312 };
const underQuota: QuotaUsage = { ...overQuota, spans: 310_000 };

const OTPAUTH =
  "otpauth://totp/ctxflow:ana%40acme.io?secret=JBSWY3DPEHPK3PXP&issuer=ctxflow";
const BACKUP_CODES = [
  "k3f9a-02xqz",
  "p81dm-7vnc4",
  "zt5hw-q9b0e",
  "m2y6r-3ujdf",
  "c7ln1-8gk5s",
  "w4a0x-b6tpe",
  "h9qv2-5ydmz",
  "e1s8u-n3rcj",
  "j6b3k-0wafg",
  "x5o7t-4ilhv",
];
const confirmCase = ref<"typed" | "loading" | "plain" | null>(null);
const open = (c: "typed" | "loading" | "plain"): void => {
  confirmCase.value = c;
};
const confirmOpen = computed({
  get: () => confirmCase.value !== null,
  set: (v) => {
    if (!v) confirmCase.value = null;
  },
});
const noop = (): void => {};
</script>

<template>
  <div class="flex flex-col gap-12" data-testid="kit-account-data">
    <div class="flex flex-col gap-3">
      <h3 class="text-sm font-medium">Volume banner · in the app layout</h3>
      <p class="text-sm text-muted-foreground">
        Not dismissable. Hidden under the quota; warning over the quota;
        destructive over the hard cap.
      </p>
      <div
        class="overflow-hidden rounded-xl border border-border"
        data-testid="kit-volume"
      >
        <div
          class="flex flex-col gap-3 bg-background p-3"
          data-testid="kit-volume-warning"
        >
          <VolumeBanner :usage="overQuota" />
        </div>
        <div
          class="flex flex-col gap-3 border-t border-border bg-background p-3"
          data-testid="kit-volume-cap"
        >
          <VolumeBanner :usage="overCap" />
        </div>
        <p
          class="border-t border-border bg-background px-3 py-2 font-mono text-xs text-muted-foreground"
        >
          Under quota (310,000 of 1,000,000): renders nothing
          <VolumeBanner :usage="underQuota" />
        </p>
      </div>
    </div>

    <div class="flex flex-col gap-3" data-testid="kit-confirm">
      <h3 class="text-sm font-medium">ConfirmDialog</h3>
      <div class="flex flex-wrap gap-3">
        <Button
          variant="outline"
          data-testid="kit-confirm-typed"
          @click="open('typed')"
          >Type the name</Button
        >
        <Button
          variant="outline"
          data-testid="kit-confirm-loading"
          @click="open('loading')"
          >Loading</Button
        >
        <Button
          variant="outline"
          data-testid="kit-confirm-plain"
          @click="open('plain')"
          >Without name</Button
        >
      </div>
      <ConfirmDialog
        v-model:open="confirmOpen"
        :title="
          confirmCase === 'plain'
            ? 'Remove marta@acme.io?'
            : 'Delete project “checkout-agent”?'
        "
        :expected="confirmCase === 'plain' ? undefined : 'checkout-agent'"
        :loading="confirmCase === 'loading'"
        :confirm-label="
          confirmCase === 'plain' ? 'Remove member' : 'Delete project'
        "
        testid="kit-dialog"
        @confirm="noop"
      >
        <p v-if="confirmCase === 'plain'" class="text-muted-foreground">
          They lose access now. API keys they created keep working.
        </p>
        <ImpactSummary v-else :impact="impact" :now="NOW" />
      </ConfirmDialog>
      <p class="text-sm text-muted-foreground">
        Impact summary, as shown inside the dialog:
      </p>
      <div
        class="max-w-lg rounded-xl border border-border bg-popover p-5 text-sm"
        data-testid="kit-impact"
      >
        <ImpactSummary :impact="impact" :now="NOW" />
      </div>
    </div>

    <div class="flex flex-col gap-3" data-testid="kit-danger-zone">
      <h3 class="text-sm font-medium">DangerZone · project, environment</h3>
      <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <DangerZone
          scope="project"
          name="checkout-agent"
          :impact="impact"
          :now="NOW"
        />
        <DangerZone
          scope="environment"
          name="staging"
          :impact="envImpact"
          :now="NOW"
        />
      </div>
      <h3 class="mt-3 text-sm font-medium">
        DangerZone · admin (cannot delete)
      </h3>
      <div class="max-w-xl">
        <DangerZone
          scope="project"
          name="checkout-agent"
          :impact="impact"
          :now="NOW"
          :can-delete="false"
        />
      </div>
    </div>

    <div class="flex flex-col gap-3" data-testid="kit-members">
      <h3 class="text-sm font-medium">MembersTable · owner view, one owner</h3>
      <MembersTable
        :members="members"
        current-user-id="u1"
        can-manage
        is-owner
      />
      <h3 class="mt-3 text-sm font-medium">
        Admin view: owner rows have no role select and no remove
      </h3>
      <MembersTable
        :members="members"
        current-user-id="u2"
        can-manage
        :is-owner="false"
        data-testid="kit-members-admin"
      />
      <h3 class="mt-3 text-sm font-medium">
        Two owners (can leave) · member view (read-only)
      </h3>
      <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <MembersTable
          :members="twoOwners"
          current-user-id="u2"
          can-manage
          is-owner
        />
        <MembersTable
          :members="members"
          current-user-id="u3"
          :can-manage="false"
          :is-owner="false"
        />
      </div>
    </div>

    <div class="flex flex-col gap-3" data-testid="kit-org-settings">
      <h3 class="text-sm font-medium">Organization settings page</h3>
      <div class="rounded-xl border border-border bg-background p-4 sm:p-8">
        <OrgSettings
          name="Acme"
          :member-count="5"
          :impact="orgImpact"
          :now="NOW"
          can-manage
          can-delete
        />
      </div>
    </div>

    <div class="flex flex-col gap-3" data-testid="kit-account-settings">
      <h3 class="text-sm font-medium">
        Account settings · allowed, and blocked by the sole-owner rule
      </h3>
      <div class="grid grid-cols-1 gap-6 xl:grid-cols-2">
        <div
          class="rounded-xl border border-border bg-background p-4 sm:p-6"
          data-testid="kit-account-ok"
        >
          <AccountSettings
            email="ana@acme.io"
            :impact="accountImpact"
            :now="NOW"
          />
        </div>
        <div
          class="rounded-xl border border-border bg-background p-4 sm:p-6"
          data-testid="kit-account-blocked"
        >
          <AccountSettings
            email="ana@acme.io"
            :impact="accountImpact"
            :now="NOW"
            :blocked-by="[{ id: 'org-1', organization: 'Acme', members: 5 }]"
          />
        </div>
      </div>
    </div>

    <div class="flex flex-col gap-3" data-testid="kit-two-factor">
      <h3 class="text-sm font-medium">
        Two-factor authentication · off, enrolling, wrong code, backup codes, on
      </h3>
      <div class="grid grid-cols-1 gap-6 xl:grid-cols-2">
        <TwoFactorSettings :enabled="false" />
        <TwoFactorSettings
          :enabled="false"
          :setup="{ secret: 'JBSW Y3DP EHPK 3PXP', otpauthUri: OTPAUTH }"
        />
        <TwoFactorSettings
          :enabled="false"
          :setup="{ secret: 'JBSW Y3DP EHPK 3PXP', otpauthUri: OTPAUTH }"
          code-error
        />
        <TwoFactorSettings :enabled="true" :backup-codes="BACKUP_CODES" />
        <TwoFactorSettings :enabled="true" :backup-remaining="8" />
      </div>
    </div>

    <div class="flex flex-col gap-3" data-testid="kit-two-factor-step">
      <h3 class="text-sm font-medium">
        Sign-in step · code, backup code, error
      </h3>
      <div
        class="grid grid-cols-1 items-start justify-items-center gap-6 lg:grid-cols-3"
      >
        <TwoFactorStep />
        <TwoFactorStep error />
        <TwoFactorStep pending />
      </div>
    </div>

    <div class="flex flex-col gap-3" data-testid="kit-end-user">
      <h3 class="text-sm font-medium">
        End-user data · before search, found, empty
      </h3>
      <div class="grid grid-cols-1 gap-8 xl:grid-cols-2">
        <EndUserData :result="null" can-erase />
        <EndUserData :result="found" can-erase />
        <EndUserData
          :result="{ userId: 'user_000', rows: [], shared: noShared }"
          can-erase
        />
        <EndUserData :result="found" :can-erase="false" />
        <EndUserData
          :result="found"
          :pending="{ userId: 'user_8f3a21', eraseAt: '2026-12-12T12:00:00Z' }"
          can-erase
        />
      </div>
    </div>

    <div class="flex flex-col gap-3" data-testid="kit-retention">
      <h3 class="text-sm font-medium">Ledger retention · per environment</h3>
      <div class="grid max-w-2xl grid-cols-1 gap-6 md:grid-cols-2">
        <div class="flex flex-col gap-2">
          <p class="font-mono text-xs text-muted-foreground">
            production · 90 days
          </p>
          <LedgerRetention slug="production" :days="90" />
        </div>
        <div class="flex flex-col gap-2">
          <p class="font-mono text-xs text-muted-foreground">
            staging · forever
          </p>
          <LedgerRetention slug="staging" :days="null" />
        </div>
        <div class="flex flex-col gap-2">
          <p class="font-mono text-xs text-muted-foreground">read-only</p>
          <LedgerRetention slug="qa" :days="30" :can-edit="false" />
        </div>
      </div>
    </div>

    <div class="flex flex-col gap-3" data-testid="kit-export">
      <h3 class="text-sm font-medium">Project export</h3>
      <div class="flex max-w-2xl flex-col gap-6">
        <ProjectExport
          :ndjson-href="'#'"
          :csv-href="{ events: '#', text: '#' }"
          filename="checkout-agent"
          can-export
        />
        <ProjectExport
          :ndjson-href="'#'"
          :csv-href="{ events: '#', text: '#' }"
          filename="checkout-agent"
        />
        <ProjectExport
          :ndjson-href="'#'"
          :csv-href="{ events: '#', text: '#' }"
          filename="checkout-agent"
          can-export
          exhausted
        />
      </div>
    </div>
  </div>
</template>
