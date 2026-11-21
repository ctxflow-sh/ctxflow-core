<script setup lang="ts">
/** Members and pending invitations of the active organization. */
import { toast } from "vue-sonner";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { errorMessage } from "@/lib/errors";
import type { OrgRole } from "../../shared/access";

useHead({ title: "Members · ctxflow" });

const { can } = useOrgRole();
const INVITE_ROLES: OrgRole[] = ["admin", "member", "viewer"];

// Better Auth client calls are browser-only, so this loads after hydration.
const { data: organization, refresh } = useAsyncData(
  "full-organization",
  async () => {
    const { data } = await useAuthClient().organization.getFullOrganization();
    return data;
  },
  { server: false },
);

const email = ref("");
const role = ref<OrgRole>("viewer");
const pending = ref(false);

const pendingInvitations = computed(
  () =>
    organization.value?.invitations.filter((i) => i.status === "pending") ?? [],
);

async function invite(): Promise<void> {
  if (email.value.trim() === "" || pending.value) return;
  pending.value = true;
  const { error } = await useAuthClient().organization.inviteMember({
    email: email.value.trim(),
    role: role.value,
  });
  pending.value = false;
  if (error) {
    toast.error(errorMessage(error, "Could not send the invitation."));
    return;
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
      <h1 class="text-2xl font-semibold tracking-[-0.02em]">Members</h1>
      <p class="text-sm text-muted-foreground">
        Roles apply to the whole organization.
      </p>
    </div>

    <form
      v-if="can({ invitation: ['create'] })"
      class="flex items-end gap-3"
      @submit.prevent="invite"
    >
      <div class="flex flex-1 flex-col gap-1.75">
        <Label for="invite-email">Invite by email</Label>
        <Input
          id="invite-email"
          v-model="email"
          type="email"
          placeholder="teammate@example.com"
          data-testid="invite-email"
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
          <SelectContent>
            <SelectItem v-for="r in INVITE_ROLES" :key="r" :value="r">{{
              r
            }}</SelectItem>
          </SelectContent>
        </Select>
      </div>
      <Button
        type="submit"
        data-testid="invite-submit"
        :disabled="pending || email.trim() === ''"
      >
        Invite
      </Button>
    </form>

    <div class="rounded-xl border border-border bg-card">
      <Table data-testid="member-list">
        <TableHeader>
          <TableRow>
            <TableHead>Member</TableHead>
            <TableHead class="text-right">Role</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          <TableRow
            v-for="m in organization?.members"
            :key="m.id"
            :data-testid="`member-row-${m.user.email}`"
          >
            <TableCell>
              {{ m.user.email }}
            </TableCell>
            <TableCell class="text-right">
              <Badge variant="soft">{{ m.role }}</Badge>
            </TableCell>
          </TableRow>
        </TableBody>
      </Table>
    </div>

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
                v-if="can({ invitation: ['cancel'] })"
                variant="ghost"
                size="sm"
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
