<script setup lang="ts">
/** Showcase of the "Account and data" components with mock data, for `/ui-kit`. */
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
import BlockingBanner from "@/components/app/BlockingBanner.vue";
import NotificationItem from "@/components/app/NotificationItem.vue";
import { Button } from "@/components/ui/button";
import type {
  DeleteImpact,
  EndUserCounts,
  MemberRow,
} from "@/lib/account-data";
import type { NotificationItemData } from "@/lib/notification-view";

import type { ErasureSharedBody as SharedData } from "@/generated/api/types.gen";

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
  { id: "m1", userId: "u1", email: "ana@example.com", role: "owner" },
  { id: "m2", userId: "u2", email: "luis@example.com", role: "admin" },
  { id: "m3", userId: "u3", email: "marta@example.com", role: "member" },
  { id: "m4", userId: "u4", email: "pau@example.com", role: "viewer" },
];
const twoOwners: MemberRow[] = [
  { id: "m1", userId: "u1", email: "ana@example.com", role: "owner" },
  { id: "m2", userId: "u2", email: "luis@example.com", role: "owner" },
  { id: "m3", userId: "u3", email: "marta@example.com", role: "viewer" },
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
      scores: 14,
    },
    {
      environment: "staging",
      traces: 3,
      spans: 40,
      conversations: 1,
      turns: 3,
      scores: 0,
    },
  ],
};

const atCap: NotificationItemData = {
  ref: "kit-cap",
  kind: "quota.cap",
  type: "condition",
  severity: "critical",
  blocking: true,
  scope: "organization",
  organizationId: "kit",
  projectId: null,
  environmentId: null,
  title: "Span limit reached",
  body: "Ingest answers 429 until 1 January 2027: the cap of 5,000,000 spans is reached. Nothing new is stored.",
  actions: [{ label: "View plan", href: "/license" }],
  occurrences: 1,
  createdAt: "2026-12-01T00:00:00Z",
  lastAt: "2026-12-01T00:00:00Z",
  expiresAt: null,
  resolvedAt: null,
  read: false,
  archived: false,
};
const overQuota: NotificationItemData = {
  ...atCap,
  ref: "kit-over",
  kind: "quota.over",
  severity: "warning",
  blocking: false,
  title: "Over the span quota",
  body: "Data is still stored.",
  read: true,
};

const GUIDE = { label: "Upgrade guide", href: "https://example.test/upgrade" };
const NOTES = { label: "Release notes", href: "https://example.test/notes" };
const outdated: NotificationItemData = {
  ...atCap,
  ref: "kit-outdated",
  kind: "version.outdated",
  severity: "info",
  blocking: false,
  scope: "instance",
  organizationId: null,
  title: "ctxflow 0.8.1 is available",
  body: "This server runs 0.8.0.",
  actions: [NOTES, GUIDE],
};
const unsupported: NotificationItemData = {
  ...outdated,
  ref: "kit-unsupported",
  kind: "version.unsupported",
  severity: "warning",
  title: "Version 0.8.0 is no longer supported",
  body: "Upgrade to 0.8.1 to keep getting fixes.",
};
const security: NotificationItemData = {
  ...outdated,
  ref: "kit-security",
  kind: "version.security",
  severity: "critical",
  blocking: true,
  title: "Security update: upgrade to 0.8.1",
  body: "This server runs 0.8.0, which has a known high severity vulnerability.",
  actions: [
    { label: "View advisory", href: "https://example.test/advisory" },
    GUIDE,
  ],
};
const advisory: NotificationItemData = {
  ...security,
  ref: "kit-advisory",
  kind: "version.advisory",
  severity: "warning",
  blocking: false,
  body: "This server runs 0.8.0, which has 2 known vulnerabilities, the worst of medium severity.",
};
const versionItems = [security, advisory, unsupported, outdated];
const archived: NotificationItemData = {
  ...outdated,
  ref: "kit-archived",
  read: true,
  archived: true,
};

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
      <h3 class="text-sm font-medium">Notifications · banner and items</h3>
      <p class="text-sm text-muted-foreground">
        One banner, for what blocks. A blocking item can be read but not
        archived or deleted.
      </p>
      <div
        class="overflow-hidden rounded-xl border border-border bg-background"
        data-testid="kit-notifications"
      >
        <BlockingBanner :item="atCap" :more="1" />
        <ul>
          <NotificationItem :item="atCap" :now="NOW" />
          <NotificationItem :item="overQuota" :now="NOW" />
        </ul>
      </div>
      <p class="text-sm text-muted-foreground">
        Version of the server: one of these at a time, to instance admins only.
      </p>
      <div
        class="overflow-hidden rounded-xl border border-border bg-background"
        data-testid="kit-notifications-version"
      >
        <BlockingBanner :item="security" :more="1" />
        <ul>
          <NotificationItem
            v-for="item in versionItems"
            :key="item.ref"
            :item="item"
            :now="NOW"
          />
          <NotificationItem :item="archived" :now="NOW" />
        </ul>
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
            ? 'Remove marta@example.com?'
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
            email="ana@example.com"
            :impact="accountImpact"
            :now="NOW"
          />
        </div>
        <div
          class="rounded-xl border border-border bg-background p-4 sm:p-6"
          data-testid="kit-account-blocked"
        >
          <AccountSettings
            email="ana@example.com"
            :impact="accountImpact"
            :now="NOW"
            :blocked-by="[{ id: 'org-1', organization: 'Acme', members: 5 }]"
          />
        </div>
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
