<script setup lang="ts">
/**
 * Name and delete of a project, environment, organization or account. Rename is a small form;
 * delete opens `ConfirmDialog` with the impact summary and asks to type the name. Presentational:
 * the parent sends the requests and sets `renaming` / `deleting`.
 */
import { TriangleAlertIcon } from "@lucide/vue";
import { computed, nextTick, ref, useId, watch } from "vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import ImpactSummary from "@/components/app/ImpactSummary.vue";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  rolesLabel,
  type BlockedOrganization,
  type DeleteImpact,
  type DeleteScope,
} from "@/lib/account-data";

const props = withDefaults(
  defineProps<{
    scope: DeleteScope;
    /** Current name; for an account, the email. This is what the user types to confirm. */
    name: string;
    /** Null until the impact has loaded: the dialog shows a loading state, never zero counts. */
    impact: DeleteImpact | null;
    now: number;
    /** Owner or admin may rename and delete; without it (and without `canDelete`) the section is not shown. */
    canManage?: boolean;
    /** Defaults to `canManage`; an organization is deleted by an owner only. */
    canDelete?: boolean;
    renaming?: boolean;
    deleting?: boolean;
    /** The account cannot be deleted until the user hands over or deletes these organizations. */
    blockedBy?: BlockedOrganization[];
  }>(),
  {
    canManage: true,
    canDelete: undefined,
    renaming: false,
    deleting: false,
    blockedBy: () => [],
  },
);
const emit = defineEmits<{ rename: [name: string]; delete: [] }>();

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
const renamable = computed(() => props.scope !== "account");

const draft = ref(props.name);
watch(
  () => props.name,
  (name) => (draft.value = name),
);
const renameInput = ref<InstanceType<typeof Input> | null>(null);
// The input is disabled while saving, which drops focus to <body>: give it back when the save ends.
watch(
  () => props.renaming,
  async (now, before) => {
    if (!before || now) return;
    await nextTick();
    const el = renameInput.value?.$el;
    if (
      el instanceof HTMLElement &&
      (document.activeElement === null ||
        document.activeElement === document.body)
    )
      el.focus();
  },
);
const renameDirty = computed(
  () => draft.value.trim() !== "" && draft.value.trim() !== props.name,
);

/** The parent can close the dialog (`v-model:open`) once the delete succeeds. */
const confirmOpen = defineModel<boolean>("open", { default: false });
const titleId = useId();
const renameId = useId();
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
    class="flex flex-col gap-5"
    :data-testid="`danger-zone-${scope}`"
    :aria-labelledby="titleId"
  >
    <form
      v-if="renamable"
      class="flex items-end gap-3"
      :data-testid="`rename-form-${scope}`"
      @submit.prevent="renameDirty && emit('rename', draft.trim())"
    >
      <div class="flex flex-1 flex-col gap-1.75">
        <Label :for="renameId">Name</Label>
        <Input
          :id="renameId"
          ref="renameInput"
          v-model="draft"
          :disabled="!canManage || renaming"
          :data-testid="`rename-input-${scope}`"
        />
      </div>
      <Button
        v-if="canManage"
        type="submit"
        variant="outline"
        :disabled="!renameDirty || renaming"
        :data-testid="`rename-save-${scope}`"
      >
        Save
      </Button>
    </form>

    <div
      class="flex flex-col gap-4 rounded-xl border border-destructive/40 bg-card p-5"
    >
      <h2
        :id="titleId"
        class="flex items-center gap-2 font-mono text-[11px] tracking-[0.18em] text-destructive uppercase"
      >
        <TriangleAlertIcon class="size-3.5" aria-hidden="true" />
        Danger zone
      </h2>

      <Alert v-if="blocked" status="warning" data-testid="danger-blocked">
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
                (b.others && rolesLabel(b.others)) || `${b.members} members`
              }}</span>: transfer the owner role or delete the organization.
            </li>
          </ul>
        </AlertDescription>
      </Alert>

      <div
        v-if="mayDelete"
        class="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between"
      >
        <div class="flex flex-col gap-0.5">
          <h3 class="text-sm font-medium">{{ copy.title }}</h3>
          <p class="text-sm text-muted-foreground">{{ copy.body }}</p>
        </div>
        <Button
          variant="destructive"
          class="shrink-0"
          :disabled="blocked || deleting"
          :data-testid="`delete-open-${scope}`"
          @click="confirmOpen = true"
        >
          {{ copy.button }}
        </Button>
      </div>
      <p
        v-else
        class="text-sm text-muted-foreground"
        :data-testid="`danger-readonly-${scope}`"
      >
        Only an owner can delete the {{ copy.noun }}.
      </p>
    </div>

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
