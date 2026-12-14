<script setup lang="ts">
/**
 * What a delete takes with it: who loses access, what is deleted, active keys, the last
 * ingest and the grace notice. Shown inside `ConfirmDialog`, so counts are the server's real ones.
 */
import { computed } from "vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  accessLossLabel,
  PURGE_GRACE_DAYS,
  restoreNotice,
  rolesLabel,
  type DeleteImpact,
  type DeleteScope,
} from "@/lib/account-data";
import { formatAgo } from "@/lib/api-keys";
import { plural } from "@/lib/format";

const props = defineProps<{
  impact: DeleteImpact;
  /** Current time in ms, for the last-ingest age. */
  now: number;
  /** A purge-now: no grace period, so the closing notice says the erase is immediate. */
  immediate?: boolean;
  /** What is deleted; says who can restore it during the grace period. */
  scope?: DeleteScope;
  /** The counts of `membersLosingAccess` hold the current user, who is named "You". */
  includesYou?: boolean;
}>();

const NUMBER = new Intl.NumberFormat("en-US");
const accessLoss = computed(() => {
  const counts = props.impact.membersLosingAccess;
  if (counts === undefined) return null;
  // A delete that is already pending: access was lost when it was requested, so this is not news.
  if (props.immediate) {
    const list = rolesLabel(counts);
    return list === null ? null : `${list} already lost access`;
  }
  return accessLossLabel(counts, props.includesYou);
});
/** `no spans`, never `about 0`; the server reads the figure from the chain heads, so it is approximate. */
function spansLabel(spans: number): string {
  if (spans === 0) return "no spans";
  return `about ${NUMBER.format(spans)} ${spans === 1 ? "span" : "spans"}`;
}
const onlyYou = computed(() => accessLoss.value === "You lose access");
const restore = computed(() =>
  props.scope ? restoreNotice(props.scope) : null,
);
const deletes = computed(() => {
  const { projects, environments, spans } = props.impact;
  return [
    ...(projects === null ? [] : [plural(projects, "project")]),
    ...(environments === null ? [] : [plural(environments, "environment")]),
    spansLabel(spans),
  ];
});
</script>

<template>
  <div class="flex flex-col gap-3" data-testid="impact-summary">
    <Alert
      v-if="accessLoss"
      variant="destructive"
      status="destructive"
      data-testid="impact-access"
    >
      <AlertTitle class="font-medium">{{ accessLoss }}</AlertTitle>
      <AlertDescription v-if="!immediate">
        {{
          onlyYou
            ? "Your session in this organization ends now."
            : "Your session and theirs in this organization end now."
        }}
      </AlertDescription>
    </Alert>

    <ul
      class="flex flex-col divide-y divide-border rounded-lg border border-border bg-card"
    >
      <li class="flex items-baseline justify-between gap-4 px-3.5 py-2.5">
        <span class="text-muted-foreground">Deleted</span>
        <span class="text-right tabular-nums" data-testid="impact-deletes">{{
          deletes.join(" · ")
        }}</span>
      </li>
      <li
        v-if="impact.alsoDeletesOrganizations?.length"
        class="flex items-baseline justify-between gap-4 px-3.5 py-2.5"
      >
        <span class="text-muted-foreground">Organizations</span>
        <span class="text-right" data-testid="impact-orgs"
          >{{ impact.alsoDeletesOrganizations.join(", ") }} (you are the only
          member)</span
        >
      </li>
      <li
        v-if="impact.pendingInvitations !== undefined && !immediate"
        class="flex items-baseline justify-between gap-4 px-3.5 py-2.5"
      >
        <span class="text-muted-foreground">Invitations</span>
        <span class="text-right" data-testid="impact-invitations">{{
          impact.pendingInvitations === 0
            ? "none pending"
            : `${plural(impact.pendingInvitations, "pending invitation")} ${impact.pendingInvitations === 1 ? "is" : "are"} cancelled`
        }}</span>
      </li>
      <li class="flex items-baseline justify-between gap-4 px-3.5 py-2.5">
        <span class="text-muted-foreground">Active API keys</span>
        <span class="tabular-nums" data-testid="impact-keys">{{
          impact.activeApiKeys === 0
            ? "none"
            : immediate
              ? `${impact.activeApiKeys} revoked by the delete, erased for good`
              : `${impact.activeApiKeys} stop working at once`
        }}</span>
      </li>
      <li class="flex items-baseline justify-between gap-4 px-3.5 py-2.5">
        <span class="text-muted-foreground">Last ingest</span>
        <span data-testid="impact-last-ingest">{{
          impact.lastIngestAt === null
            ? "never"
            : formatAgo(impact.lastIngestAt, now)
        }}</span>
      </li>
    </ul>

    <p
      v-if="immediate"
      class="font-medium text-destructive"
      data-testid="impact-immediate"
    >
      The data is erased for good now. No one can restore it.
    </p>
    <p v-else class="text-muted-foreground" data-testid="impact-grace">
      The data is hidden now and erased for good after
      {{ PURGE_GRACE_DAYS }} days.
      <template v-if="restore">{{ restore }}</template>
    </p>
  </div>
</template>
