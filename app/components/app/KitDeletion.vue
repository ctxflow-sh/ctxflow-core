<script setup lang="ts">
/**
 * Showcase of the grace period and "Delete now" states of an environment, a project and an
 * organization, with mock data, for `/ui-kit`. Nothing here sends a request: the purge dialog
 * only shows the "Purging…" state for a moment.
 */
import { ChevronsUpDown } from "@lucide/vue";
import { computed, ref } from "vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import ImpactSummary from "@/components/app/ImpactSummary.vue";
import OrgPendingBanner from "@/components/app/OrgPendingBanner.vue";
import OrgPendingGroup from "@/components/app/OrgPendingGroup.vue";
import PendingDeletion from "@/components/app/PendingDeletion.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { PURGE_GRACE_DAYS, type DeleteImpact } from "@/lib/account-data";

/** Fixed clock so "3 days left" is the same on every render. */
const NOW = Date.parse("2026-12-05T12:00:00Z");

type Scope = "environment" | "project" | "organization";

const TARGETS: Record<
  Scope,
  { name: string; noun: string; lost: string; impact: DeleteImpact }
> = {
  environment: {
    name: "staging",
    noun: "environment",
    lost: "its data and API keys",
    impact: {
      projects: null,
      environments: null,
      spans: 48_200,
      activeApiKeys: 1,
      lastIngestAt: "2026-12-05T11:58:00Z",
    },
  },
  project: {
    name: "checkout-agent",
    noun: "project",
    lost: "its environments, data and API keys",
    impact: {
      projects: 1,
      environments: 3,
      spans: 912_040,
      activeApiKeys: 3,
      lastIngestAt: "2026-12-05T11:58:00Z",
    },
  },
  organization: {
    name: "Acme",
    noun: "organization",
    lost: "its projects, data and invitations",
    impact: {
      membersLosingAccess: { viewer: 3, admin: 1 },
      projects: 2,
      environments: 5,
      spans: 1_284_310,
      activeApiKeys: 4,
      lastIngestAt: "2026-12-05T11:58:00Z",
    },
  },
};

/** Purge times: a fresh grace period, one that ends soon, one that ended. */
const IN_6_DAYS = "2026-12-11T12:00:00Z";
const IN_5_HOURS = "2026-12-05T17:00:00Z";

const purgeScope = ref<Scope | null>(null);
const purging = ref(false);
const dialogOpen = computed({
  get: () => purgeScope.value !== null,
  set: (v) => {
    if (!v && !purging.value) purgeScope.value = null;
  },
});
const target = computed(() => TARGETS[purgeScope.value ?? "environment"]);
const confirmLabel = computed(() => `Delete ${target.value.noun} now`);

/** Shows the in-progress state for a moment, then closes, as the real purge would. */
function fakePurge(): void {
  purging.value = true;
  setTimeout(() => {
    purging.value = false;
    purgeScope.value = null;
  }, 2500);
}
</script>

<template>
  <div class="flex flex-col gap-12" data-testid="kit-deletion">
    <div class="flex flex-col gap-3" data-testid="kit-deletion-rows">
      <h3 class="text-sm font-medium">
        Environment and project in their grace period · owner or admin
      </h3>
      <p class="text-sm text-muted-foreground">
        The row is tinted, struck through and marked with the "Pending deletion"
        badge and the days left, so it never reads as live. "Cancel deletion"
        restores it; "Delete now" opens the confirm below and cannot be undone.
      </p>
      <div class="overflow-hidden rounded-xl border border-border">
        <Table>
          <TableBody>
            <TableRow
              class="bg-destructive/5 text-muted-foreground"
              data-testid="kit-env-pending"
            >
              <TableCell>
                <PendingDeletion
                  name="staging"
                  :purge-after="IN_6_DAYS"
                  :now="NOW"
                  testid="kit-env-cancel-deletion"
                  purge-testid="kit-env-purge-now"
                  :lost="TARGETS.environment.lost"
                  can-cancel
                  can-purge
                  @purge="purgeScope = 'environment'"
                />
              </TableCell>
            </TableRow>
            <TableRow
              class="bg-destructive/5 text-muted-foreground"
              data-testid="kit-project-pending"
            >
              <TableCell>
                <PendingDeletion
                  name="checkout-agent"
                  :purge-after="IN_5_HOURS"
                  :now="NOW"
                  testid="kit-project-cancel-deletion"
                  purge-testid="kit-project-purge-now"
                  :lost="TARGETS.project.lost"
                  can-cancel
                  can-purge
                  @purge="purgeScope = 'project'"
                />
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
      <div class="flex flex-wrap gap-3">
        <Button
          variant="outline"
          data-testid="kit-purge-open-environment"
          @click="purgeScope = 'environment'"
          >Open the confirm · environment</Button
        >
        <Button
          variant="outline"
          data-testid="kit-purge-open-project"
          @click="purgeScope = 'project'"
          >Open the confirm · project</Button
        >
        <Button
          variant="outline"
          data-testid="kit-purge-open-organization"
          @click="purgeScope = 'organization'"
          >Open the confirm · organization</Button
        >
      </div>
      <ConfirmDialog
        v-model:open="dialogOpen"
        :title="`Delete ${target.noun} “${target.name}” now?`"
        :expected="target.name"
        :confirm-label="confirmLabel"
        loading-label="Purging…"
        :loading="purging"
        testid="kit-purge"
        @confirm="fakePurge"
      >
        <Alert
          variant="destructive"
          status="destructive"
          data-testid="kit-purge-warning"
        >
          <AlertTitle class="font-medium">This cannot be undone</AlertTitle>
          <AlertDescription>
            <p>
              Deleting now skips the {{ PURGE_GRACE_DAYS }}-day grace period.
              <strong class="text-foreground">{{ target.name }}</strong> is
              erased at once and cannot be restored.
            </p>
          </AlertDescription>
        </Alert>
        <ImpactSummary :impact="target.impact" :now="NOW" immediate />
      </ConfirmDialog>
    </div>

    <div class="flex flex-col gap-3" data-testid="kit-deletion-states">
      <h3 class="text-sm font-medium">
        Purging · a big entity can take a short while to disappear
      </h3>
      <div class="overflow-hidden rounded-xl border border-border">
        <Table>
          <TableBody>
            <TableRow
              class="bg-destructive/5 text-muted-foreground"
              data-testid="kit-env-purging"
            >
              <TableCell>
                <PendingDeletion
                  name="staging"
                  :purge-after="IN_6_DAYS"
                  :now="NOW"
                  testid="kit-env-purging-cancel-deletion"
                  :lost="TARGETS.environment.lost"
                  can-cancel
                  can-purge
                  purging
                />
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>

      <h3 class="mt-3 text-sm font-medium">
        Read-only · a member or a viewer sees the state and no button
      </h3>
      <div class="overflow-hidden rounded-xl border border-border">
        <Table>
          <TableBody>
            <TableRow
              class="bg-destructive/5 text-muted-foreground"
              data-testid="kit-env-readonly"
            >
              <TableCell>
                <PendingDeletion
                  name="staging"
                  :purge-after="IN_6_DAYS"
                  :now="NOW"
                  testid="kit-env-readonly-cancel-deletion"
                  :lost="TARGETS.environment.lost"
                  :can-cancel="false"
                />
              </TableCell>
            </TableRow>
          </TableBody>
        </Table>
      </div>
    </div>

    <div class="flex flex-col gap-3" data-testid="kit-deletion-org">
      <h3 class="text-sm font-medium">
        Pending-organization page · owner, purging, read-only
      </h3>
      <p class="text-sm text-muted-foreground">
        An organization is restored and purged by an owner only.
      </p>
      <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
        <OrgPendingBanner
          name="Acme"
          :purge-after="IN_6_DAYS"
          :now="NOW"
          can-purge
          @purge="purgeScope = 'organization'"
        />
        <OrgPendingBanner
          name="Acme"
          :purge-after="IN_6_DAYS"
          :now="NOW"
          can-purge
          purging
        />
        <OrgPendingBanner
          name="Acme"
          :purge-after="IN_5_HOURS"
          :now="NOW"
          :can-cancel="false"
        />
      </div>
    </div>

    <div class="flex flex-col gap-3" data-testid="kit-deletion-switcher">
      <h3 class="text-sm font-medium">
        Organization switcher · "Pending deletion" group
      </h3>
      <div>
        <DropdownMenu>
          <DropdownMenuTrigger as-child>
            <Button
              variant="outline"
              class="w-56 justify-between"
              data-testid="kit-switcher-trigger"
            >
              Acme
              <ChevronsUpDown />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" class="w-64">
            <DropdownMenuLabel>Organizations</DropdownMenuLabel>
            <DropdownMenuItem>Acme</DropdownMenuItem>
            <DropdownMenuItem>Northwind</DropdownMenuItem>
            <OrgPendingGroup
              :now="NOW"
              :organizations="[
                { id: 'o1', name: 'Globex', purgeAfter: IN_6_DAYS },
                { id: 'o2', name: 'Initech', purgeAfter: IN_5_HOURS },
                {
                  id: 'o3',
                  name: 'Umbrella',
                  purgeAfter: IN_6_DAYS,
                  purging: true,
                },
              ]"
            />
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
    </div>
  </div>
</template>
