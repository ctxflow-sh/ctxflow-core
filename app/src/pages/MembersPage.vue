<script setup lang="ts">
/** Members and pending invitations of the active organization. */
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { toast } from "vue-sonner";
import MembersTable from "@/components/app/MembersTable.vue";
import ResetLinkDialog from "@/components/app/ResetLinkDialog.vue";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  cancelInvitation,
  createPasswordResetLink,
  inviteMember,
  leaveOrganization,
  removeMember as removeMemberRequest,
  transferOrganizationOwnership,
  updateMemberRole,
} from "@/generated/api/sdk.gen";
import { useCanManageLicense } from "@/composables/useLicenseStatus";
import { useFullOrganization } from "@/composables/useFullOrganization";
import { useOrganizationChange } from "@/composables/useOrganizationChange";
import { useOrgRole } from "@/composables/useOrgRole";
import { useSession } from "@/composables/useSession";
import { copyText } from "@/lib/clipboard";
import { errorEnvelopeCode, errorMessage, errorStatus } from "@/lib/errors";
import { invitationLink } from "@/lib/invitation-link";
import { authProvidersQueryOptions } from "@/lib/query-client";
import { emailError } from "@/lib/validation";
import type { MemberRow } from "@/lib/account-data";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { parseOrgRole, ROLE_DESCRIPTIONS, type OrgRole } from "#shared/access";
import EdgePage from "@/components/app/EdgePage.vue";
import PageNote from "@/components/app/PageNote.vue";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import ViewHeader from "@/components/views/ViewHeader.vue";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";

useTitle("Members · ctxflow");

const router = useRouter();
const queryClient = useQueryClient();
const afterOrganizationChange = useOrganizationChange();
const { can, role: myRole, load: loadRole } = useOrgRole();
const session = useSession();
const INVITE_ROLES: OrgRole[] = ["admin", "member", "viewer"];

const query = useFullOrganization();
const organization = computed(() => query.data.value ?? null);
const refresh = () =>
  queryClient.invalidateQueries({ queryKey: ["full-organization"] });

const { data: providers } = useQuery(authProvidersQueryOptions());
/** The invitation just created, when the instance cannot mail it: its link is shown to be sent by hand. */
const createdLink = ref<{ email: string; url: string } | null>(null);

/** An instance admin may create a reset link for another member when password sign-in is on. */
const isInstanceAdmin = useCanManageLicense();
const canResetPassword = computed(
  () => isInstanceAdmin.value && providers.value?.password === true,
);
const resetLink = ref({
  open: false,
  email: "",
  url: null as string | null,
  error: null as string | null,
  loading: false,
});

async function createResetLink(member: MemberRow): Promise<void> {
  resetLink.value = {
    open: true,
    email: member.email,
    url: null,
    error: null,
    loading: true,
  };
  const link = resetLink.value;
  const { data, error } = await createPasswordResetLink({
    path: { userId: member.userId },
  });
  // Another member was opened meanwhile: this answer is not for the dialog on screen.
  if (resetLink.value !== link) return;
  link.loading = false;
  if (error) {
    link.error =
      errorEnvelopeCode(error) === "CREDENTIAL_ACCOUNT_NOT_FOUND"
        ? "This member signs in without a password."
        : "Could not create the link. Please try again.";
    return;
  }
  link.url = data.url;
}

const email = ref("");
const role = ref<OrgRole>("viewer");
const pending = ref(false);

const members = computed<MemberRow[]>(() =>
  (organization.value?.members ?? []).flatMap((m) => {
    const role = parseOrgRole(m.role);
    return role === null
      ? []
      : [{ id: m.id, userId: m.userId, email: m.user.email, role }];
  }),
);
const currentUserId = computed(() => session.value?.user.id ?? "");
const busyId = ref<string | null>(null);

/** Runs one member request: sets `busyId`, shows the error or `done`, and reloads the list. */
async function run(
  member: MemberRow | null,
  request: () => Promise<{ error: unknown }>,
  failure: string,
  done: string | null,
): Promise<boolean> {
  busyId.value = member?.id ?? null;
  const { error } = await request();
  busyId.value = null;
  if (error) {
    toast.error(errorMessage(error, failure));
    // A 403 usually means the role changed while the page was open: re-read it so the page matches.
    await Promise.all([
      refresh(),
      errorStatus(error) === 403 ? loadRole() : undefined,
    ]);
    return false;
  }
  if (done !== null) toast.success(done);
  await Promise.all([refresh(), loadRole()]);
  return true;
}

const changeRole = (member: MemberRow, role: OrgRole) =>
  run(
    member,
    () =>
      updateMemberRole({
        body: { memberId: member.id, role },
      }),
    "Could not change the role.",
    "Role updated.",
  );

const removeMember = (member: MemberRow) =>
  run(
    member,
    () => removeMemberRequest({ body: { memberIdOrEmail: member.id } }),
    "Could not remove the member.",
    "Member removed.",
  );

const transferOwnership = (member: MemberRow) =>
  run(
    member,
    async () => {
      try {
        await transferOrganizationOwnership({
          body: { memberId: member.id },
          throwOnError: true,
        });
        return { error: null };
      } catch (error) {
        return { error };
      }
    },
    "Could not transfer ownership.",
    "Ownership transferred.",
  );

async function leave(): Promise<void> {
  const organizationId = organization.value?.id;
  if (organizationId === undefined) return;
  const organizationName = organization.value?.name ?? "the organization";
  const left = await run(
    null,
    () => leaveOrganization({ body: { organizationId } }),
    "Could not leave the organization.",
    null, // said once, after the page change
  );
  // The session no longer has an active organization: reset what was cached and let the guard re-onboard.
  if (left) {
    await afterOrganizationChange();
    await router.push("/");
    toast.success(`You left ${organizationName}.`);
  }
}

const pendingInvitations = computed(
  () =>
    organization.value?.invitations.filter((i) => i.status === "pending") ?? [],
);

/** Shown after a submit with an invalid email; cleared when the user types again. */
const emailInvalid = ref(false);
watch(email, () => (emailInvalid.value = false));

async function invite(): Promise<void> {
  if (pending.value) return;
  if (emailError(email.value.trim()) !== null) {
    emailInvalid.value = true;
    return;
  }
  pending.value = true;
  const invitedEmail = email.value.trim();
  createdLink.value = null;
  const { data, error } = await inviteMember({
    body: { email: invitedEmail, role: role.value },
  });
  pending.value = false;
  if (error) {
    toast.error(errorMessage(error, "Could not send the invitation."));
    return;
  }
  if (providers.value && !providers.value.mail) {
    createdLink.value = {
      email: invitedEmail,
      url: invitationLink(providers.value.baseUrl, data.id),
    };
  }
  email.value = "";
  toast.success("Invitation created.");
  await refresh();
}

async function cancel(invitationId: string): Promise<void> {
  const { error } = await cancelInvitation({
    body: { invitationId },
  });
  if (error) {
    toast.error(errorMessage(error, "Could not cancel the invitation."));
    return;
  }
  await refresh();
}
</script>

<template>
  <EdgePage data-testid="members-page">
    <ViewHeader title="Members" />
    <PageNote>Roles apply to the whole organization.</PageNote>

    <form
      v-if="can({ invitation: ['create'] })"
      class="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1.5 border-b border-border px-3.5 py-2"
      novalidate
      @submit.prevent="invite"
    >
      <Label for="invite-email" class="text-sm">Invite by email</Label>
      <Input
        id="invite-email"
        v-model="email"
        size="sm"
        type="email"
        placeholder="teammate@example.com"
        class="w-full sm:w-72"
        data-testid="invite-email"
        :aria-invalid="emailInvalid"
        :aria-describedby="emailInvalid ? 'invite-email-error' : undefined"
        :disabled="pending"
      />
      <Label for="invite-role" class="sr-only">Role</Label>
      <Select v-model="role">
        <SelectTrigger
          id="invite-role"
          data-testid="invite-role"
          size="sm"
          class="w-28"
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent class="max-w-72">
          <SelectItem
            v-for="r in INVITE_ROLES"
            :key="r"
            :value="r"
            :description="ROLE_DESCRIPTIONS[r]"
            :data-testid="`invite-role-option-${r}`"
            >{{ r }}</SelectItem
          >
        </SelectContent>
      </Select>
      <Button
        type="submit"
        size="sm"
        data-testid="invite-submit"
        :disabled="pending || email.trim() === ''"
      >
        Invite
      </Button>
      <p
        v-if="emailInvalid"
        id="invite-email-error"
        role="alert"
        class="text-sm text-destructive"
        data-testid="invite-email-error"
      >
        {{ emailError(email.trim()) }}
      </p>
    </form>

    <div
      v-if="createdLink"
      role="status"
      class="flex shrink-0 flex-col gap-2 border-b border-border px-3.5 py-3"
    >
      <p class="text-sm" data-testid="invitation-link">
        Mail is not configured on this server. Send this link to
        {{ createdLink.email }}.
      </p>
      <div class="flex items-center gap-2">
        <Input
          size="sm"
          readonly
          aria-label="Invitation link"
          class="font-mono text-xs"
          data-testid="invitation-link-url"
          :model-value="createdLink.url"
        />
        <Button
          type="button"
          variant="outline"
          size="sm"
          data-testid="invitation-link-copy"
          @click="copyText(createdLink.url)"
          >Copy</Button
        >
      </div>
    </div>

    <div
      v-if="!organization && query.isPending.value"
      class="flex flex-col gap-2 px-3.5 py-3"
      data-testid="members-loading"
      aria-busy="true"
    >
      <span class="sr-only">Loading…</span>
      <Skeleton class="h-8 w-full" /><Skeleton class="h-8 w-full" /><Skeleton
        class="h-8 w-full"
      />
    </div>
    <Panel v-else :border="['b']">
      <template #header>
        <PanelHeader title="Members" :count="members.length" />
      </template>
      <MembersTable
        :members="members"
        :current-user-id="currentUserId"
        :can-manage="can({ member: ['update'] })"
        :is-owner="myRole === 'owner'"
        :busy-id="busyId"
        :organization-name="organization?.name"
        :can-reset-password="canResetPassword"
        @change-role="changeRole"
        @remove="removeMember"
        @transfer="transferOwnership"
        @leave="leave"
        @reset-link="createResetLink"
      />
    </Panel>

    <ResetLinkDialog
      v-model:open="resetLink.open"
      :email="resetLink.email"
      :url="resetLink.url"
      :error="resetLink.error"
      :loading="resetLink.loading"
    />

    <Panel v-if="pendingInvitations.length" :border="['b']">
      <template #header>
        <PanelHeader
          title="Pending invitations"
          :count="pendingInvitations.length"
        />
      </template>
      <Table size="dense" :class="CARD_TABLE" data-testid="invitation-list">
        <TableHeader :class="CARD_HEAD">
          <TableRow>
            <TableHead>Pending invitation</TableHead>
            <TableHead>Role</TableHead>
            <TableHead />
          </TableRow>
        </TableHeader>
        <TableBody :class="CARD_BODY">
          <TableRow
            v-for="i in pendingInvitations"
            :key="i.id"
            :class="CARD_ROW"
            :data-testid="`invitation-row-${i.email}`"
          >
            <TableCell :class="CARD_CELL" class="max-md:col-span-2">{{
              i.email
            }}</TableCell>
            <TableCell :class="CARD_CELL"
              ><Badge variant="outline">{{ i.role }}</Badge></TableCell
            >
            <TableCell :class="CARD_CELL" class="text-right">
              <Button
                variant="ghost"
                size="sm"
                data-testid="invitation-copy-link"
                :aria-label="`Copy the invitation link for ${i.email}`"
                :disabled="!providers"
                @click="
                  providers && copyText(invitationLink(providers.baseUrl, i.id))
                "
                >Copy link</Button
              >
              <Button
                v-if="can({ invitation: ['cancel'] })"
                variant="ghost"
                size="sm"
                :aria-label="`Cancel the invitation to ${i.email}`"
                @click="cancel(i.id)"
                >Cancel</Button
              >
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </Panel>
  </EdgePage>
</template>
