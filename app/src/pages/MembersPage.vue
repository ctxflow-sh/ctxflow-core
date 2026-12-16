<script setup lang="ts">
/** Members and pending invitations of the active organization. */
import { useQuery, useQueryClient } from "@tanstack/vue-query";
import { useTitle } from "@vueuse/core";
import { computed, ref, watch } from "vue";
import { useRouter } from "vue-router";
import { toast } from "vue-sonner";
import MembersTable from "@/components/app/MembersTable.vue";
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
import { useAuthClient } from "@/composables/useAuthClient";
import { useFullOrganization } from "@/composables/useFullOrganization";
import { useOrganizationChange } from "@/composables/useOrganizationChange";
import { useOrgRole } from "@/composables/useOrgRole";
import { useSession } from "@/composables/useSession";
import { copyText } from "@/lib/clipboard";
import { errorMessage, errorStatus } from "@/lib/errors";
import { invitationLink } from "@/lib/invitation-link";
import { orpc } from "@/lib/orpc";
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
import ViewHeader from "@/components/views/ViewHeader.vue";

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
      useAuthClient().organization.updateMemberRole({
        memberId: member.id,
        role,
      }),
    "Could not change the role.",
    "Role updated.",
  );

const removeMember = (member: MemberRow) =>
  run(
    member,
    () =>
      useAuthClient().organization.removeMember({ memberIdOrEmail: member.id }),
    "Could not remove the member.",
    "Member removed.",
  );

const transferOwnership = (member: MemberRow) =>
  run(
    member,
    async () => {
      try {
        await orpc.org.transferOwnership.call({ memberId: member.id });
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
    () => useAuthClient().organization.leave({ organizationId }),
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
  const { data, error } = await useAuthClient().organization.inviteMember({
    email: invitedEmail,
    role: role.value,
  });
  pending.value = false;
  if (error) {
    toast.error(errorMessage(error, "Could not send the invitation."));
    return;
  }
  if (providers.value?.mail === false) {
    createdLink.value = {
      email: invitedEmail,
      url: invitationLink(data.id),
    };
  }
  email.value = "";
  toast.success("Invitation created.");
  await refresh();
}

async function cancel(invitationId: string): Promise<void> {
  const { error } = await useAuthClient().organization.cancelInvitation({
    invitationId,
  });
  if (error) {
    toast.error(errorMessage(error, "Could not cancel the invitation."));
    return;
  }
  await refresh();
}
</script>

<template>
  <section class="mx-auto flex max-w-3xl flex-col gap-6">
    <div>
      <ViewHeader title="Members" />
      <p class="text-sm text-muted-foreground">
        Roles apply to the whole organization.
      </p>
    </div>

    <form
      v-if="can({ invitation: ['create'] })"
      class="flex flex-col gap-1.5"
      novalidate
      @submit.prevent="invite"
    >
      <div class="flex flex-wrap items-end gap-3">
        <div class="flex min-w-full flex-1 flex-col gap-1.75 sm:min-w-56">
          <Label for="invite-email">Invite by email</Label>
          <Input
            id="invite-email"
            v-model="email"
            type="email"
            placeholder="teammate@example.com"
            data-testid="invite-email"
            :aria-invalid="emailInvalid"
            :aria-describedby="emailInvalid ? 'invite-email-error' : undefined"
            :disabled="pending"
          />
        </div>
        <div class="flex w-32 flex-col gap-1.75">
          <Label for="invite-role">Role</Label>
          <Select v-model="role">
            <SelectTrigger
              id="invite-role"
              data-testid="invite-role"
              class="w-full"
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
        </div>
        <Button type="submit" data-testid="invite-submit" :disabled="pending">
          Invite
        </Button>
      </div>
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
      class="flex flex-col gap-2 rounded-xl border border-border bg-card p-4"
    >
      <p class="text-sm" data-testid="invitation-link">
        Mail is not configured on this server. Send this link to
        {{ createdLink.email }}.
      </p>
      <div class="flex items-center gap-2">
        <Input
          readonly
          aria-label="Invitation link"
          class="font-mono text-xs"
          data-testid="invitation-link-url"
          :model-value="createdLink.url"
        />
        <Button
          type="button"
          variant="outline"
          data-testid="invitation-link-copy"
          @click="copyText(createdLink.url)"
          >Copy</Button
        >
      </div>
    </div>

    <div
      v-if="!organization && query.isPending.value"
      class="flex flex-col gap-2"
      data-testid="members-loading"
      aria-busy="true"
    >
      <span class="sr-only">Loading…</span>
      <Skeleton class="h-10 w-full" /><Skeleton class="h-10 w-full" /><Skeleton
        class="h-10 w-full"
      />
    </div>
    <MembersTable
      v-else
      :members="members"
      :current-user-id="currentUserId"
      :can-manage="can({ member: ['update'] })"
      :is-owner="myRole === 'owner'"
      :busy-id="busyId"
      :organization-name="organization?.name"
      @change-role="changeRole"
      @remove="removeMember"
      @transfer="transferOwnership"
      @leave="leave"
    />

    <div
      v-if="pendingInvitations.length"
      class="rounded-xl border border-border bg-card"
    >
      <Table data-testid="invitation-list">
        <TableHeader>
          <TableRow>
            <TableHead>Pending invitation</TableHead>
            <TableHead>Role</TableHead>
            <TableHead />
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow
            v-for="i in pendingInvitations"
            :key="i.id"
            :data-testid="`invitation-row-${i.email}`"
          >
            <TableCell>{{ i.email }}</TableCell>
            <TableCell
              ><Badge variant="outline">{{ i.role }}</Badge></TableCell
            >
            <TableCell class="text-right">
              <Button
                variant="ghost"
                size="sm"
                data-testid="invitation-copy-link"
                :aria-label="`Copy the invitation link for ${i.email}`"
                @click="copyText(invitationLink(i.id))"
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
    </div>
  </section>
</template>
