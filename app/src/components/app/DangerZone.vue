<script setup lang="ts">
/**
 * Delete of a project, environment, organization or account, as a settings section with a destructive title. It opens `ConfirmDialog` with the impact
 * summary and asks to type the name. Presentational: the parent sends the request and sets `deleting`.
 */
import { computed, useId } from "vue";
import { RouterLink } from "vue-router";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import ImpactSummary from "@/components/app/ImpactSummary.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import PanelHeader from "@/components/views/PanelHeader.vue";
import SettingsRow from "@/components/views/SettingsRow.vue";
import {
  rolesLabel,
  type BlockedOrganization,
  type DeleteImpact,
  type DeleteScope,
} from "@/lib/account-data";
import { plural } from "@/lib/format";

const props = withDefaults(
  defineProps<{
    scope: DeleteScope;
    /** Current name; for an account, the email. This is what the user types to confirm. */
    name: string;
    /** Null until the impact has loaded: the dialog shows a loading state, never zero counts. */
    impact: DeleteImpact | null;
    now: number;
    /** Owner or admin may delete; without it (and without `canDelete`) the section is not shown. */
    canManage?: boolean;
    /** Defaults to `canManage`; an organization is deleted by an owner only. */
    canDelete?: boolean;
    deleting?: boolean;
    /** The account cannot be deleted until the user hands over or deletes these organizations. */
    blockedBy?: BlockedOrganization[];
    /** Id of the active organization: a blocking organization that is not active needs a switch first. */
    activeOrganizationId?: string | null;
  }>(),
  {
    canManage: true,
    canDelete: undefined,
    deleting: false,
    blockedBy: () => [],
    activeOrganizationId: null,
  },
);
const emit = defineEmits<{ delete: [] }>();

const COPY: Record<
  DeleteScope,
  { noun: string; title: string; body: string; button: string }
> = {
  project: {
    noun: "project",
    title: "Delete this project",
    body: "Removes the project, its environments, their data and their API keys.",
    button: "Delete project",
  },
  environment: {
    noun: "environment",
    title: "Delete this environment",
    body: "Removes the environment, its data and its API keys. Other environments stay.",
    button: "Delete environment",
  },
  organization: {
    noun: "organization",
    title: "Delete this organization",
    body: "Removes the organization, its projects and data, and cancels pending invitations. Only an owner can do it.",
    button: "Delete organization",
  },
  account: {
    noun: "account",
    title: "Delete my account",
    body: "Removes your login. Organizations where you are the only member are deleted with it.",
    button: "Delete my account",
  },
};
const copy = computed(() => COPY[props.scope]);
/** The parent can close the dialog (`v-model:open`) once the delete succeeds. */
const confirmOpen = defineModel<boolean>("open", { default: false });
const titleId = useId();
/** Members lose access only when an organization goes (also via a sole-member org of the account). */
const shownImpact = computed<DeleteImpact | null>(() => {
  if (!props.impact) return null;
  const { membersLosingAccess, ...rest } = props.impact;
  const losesAccess =
    props.scope === "organization" ||
    (props.scope === "account" &&
      props.impact.alsoDeletesOrganizations?.length);
  return losesAccess ? { ...rest, membersLosingAccess } : rest;
});
const mayDelete = computed(() => props.canDelete ?? props.canManage);
const blocked = computed(() => props.blockedBy.length > 0);
</script>

<template>
  <section
    v-if="canManage || mayDelete"
    class="flex flex-col"
    :data-testid="`danger-zone-${scope}`"
    :aria-labelledby="titleId"
  >
    <PanelHeader :id="titleId" title="Danger zone" tone="destructive" />

    <div v-if="blocked" class="border-b border-border px-3.5 py-3">
      <Alert status="warning" data-testid="danger-blocked">
        <AlertTitle class="font-medium"
          >You cannot delete your account yet</AlertTitle
        >
        <AlertDescription>
          <ul class="mt-1 flex flex-col gap-1">
            <li
              v-for="b in blockedBy"
              :key="b.organization"
              data-testid="danger-blocked-org"
            >
              You are the only owner of
              <strong>{{ b.organization }}</strong> with
              <span data-testid="danger-blocked-roles">{{
                (b.others && rolesLabel(b.others)) ||
                plural(b.members, "member")
              }}</span>: transfer the owner role or delete the organization.
              <RouterLink
                v-if="b.id === activeOrganizationId"
                to="/members"
                class="font-medium underline underline-offset-4"
                data-testid="danger-blocked-members-link"
                >Open Members</RouterLink
              >
              <template v-else
                >Switch to it from the organization menu, then open
                Members.</template
              >
            </li>
          </ul>
        </AlertDescription>
      </Alert>
    </div>

    <SettingsRow v-if="mayDelete" :label="copy.title" :description="copy.body">
      <Button
        variant="destructive"
        size="sm"
        :disabled="blocked || deleting"
        :data-testid="`delete-open-${scope}`"
        @click="confirmOpen = true"
      >
        {{ copy.button }}
      </Button>
    </SettingsRow>
    <p
      v-else
      class="border-b border-border px-3.5 py-3 text-sm text-muted-foreground"
      :data-testid="`danger-readonly-${scope}`"
    >
      Only an owner can delete the {{ copy.noun }}.
    </p>

    <ConfirmDialog
      v-model:open="confirmOpen"
      :title="`Delete ${copy.noun} “${name}”?`"
      :expected="name"
      :confirm-label="copy.button"
      :loading="deleting"
      :confirm-disabled="!shownImpact"
      :testid="`delete-${scope}`"
      @confirm="emit('delete')"
    >
      <p
        v-if="!shownImpact"
        class="text-muted-foreground"
        :data-testid="`delete-${scope}-impact-loading`"
      >
        Loading what this removes…
      </p>
      <ImpactSummary
        v-else
        :impact="shownImpact"
        :now="now"
        :scope="scope"
        :includes-you="scope === 'organization' || scope === 'account'"
      />
      <p v-if="scope === 'account'" class="text-muted-foreground">
        We send a confirmation link to your email before the account is deleted.
      </p>
    </ConfirmDialog>
  </section>
</template>
