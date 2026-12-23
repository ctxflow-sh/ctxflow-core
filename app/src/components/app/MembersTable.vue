<script setup lang="ts">
/**
 * Members with row actions: change role, remove, transfer ownership, leave. The last-owner rule is explained in
 * the row: the last owner cannot be removed, demoted or leave. Presentational: events out, the
 * parent sends the requests and sets `busyId` while one is running.
 */
import {
  LogOutIcon,
  MoreHorizontalIcon,
  UserMinusIcon,
  KeyRoundIcon,
  LinkIcon,
} from "@lucide/vue";
import { computed, nextTick, ref, watch } from "vue";
import ConfirmDialog from "@/components/app/ConfirmDialog.vue";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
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
import type { MemberRow } from "@/lib/account-data";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";
import { parseOrgRole, ROLE_DESCRIPTIONS, type OrgRole } from "#shared/access";

const props = defineProps<{
  members: MemberRow[];
  currentUserId: string;
  /** Owner or admin: may change roles and remove others. */
  canManage: boolean;
  /** Only an owner may transfer the owner role. */
  isOwner: boolean;
  /** Id of the member whose request is running. */
  busyId?: string | null;
  /** Name of the organization, for the leave dialog. */
  organizationName?: string;
  /** Instance admin on an instance with password sign-in: may create a password reset link for another member. */
  canResetPassword?: boolean;
}>();
const emit = defineEmits<{
  "change-role": [member: MemberRow, role: OrgRole];
  remove: [member: MemberRow];
  transfer: [member: MemberRow];
  leave: [];
  "reset-link": [member: MemberRow];
}>();

const ASSIGNABLE: OrgRole[] = ["admin", "member", "viewer"];
const OWNER_ONLY_HINT = "Only an owner can change or remove another owner.";
const LAST_OWNER_HINT =
  "Last owner: transfer ownership to another member before changing this role, removing it or leaving.";

const ownerCount = computed(
  () => props.members.filter((m) => m.role === "owner").length,
);
const isLastOwner = (m: MemberRow): boolean =>
  m.role === "owner" && ownerCount.value === 1;
const isSelf = (m: MemberRow): boolean => m.userId === props.currentUserId;
/** The role select lists the roles to pick, plus the current one so the value always shows. */
const roleOptions = (m: MemberRow): OrgRole[] =>
  props.isOwner || m.role === "owner" ? ["owner", ...ASSIGNABLE] : ASSIGNABLE;
/** The reset link is for another member: the own password is changed in the account page. */
const canReset = (m: MemberRow): boolean =>
  props.canResetPassword === true && !isSelf(m);
/** An admin cannot touch an owner: no role select, no remove. */
const canTouch = (m: MemberRow): boolean =>
  props.canManage && (props.isOwner || m.role !== "owner");

type Action =
  | { kind: "remove"; member: MemberRow }
  | { kind: "transfer"; member: MemberRow }
  | { kind: "promote"; member: MemberRow }
  | { kind: "leave"; member: MemberRow };
const action = ref<Action | null>(null);
/** `action` is kept after close so the dialog text does not flicker during the close animation. */
const open = ref(false);
function ask(next: Action): void {
  action.value = next;
  open.value = true;
}
/**
 * An owner promotion waits until the role select has closed. The select returns focus to its trigger
 * while it closes; a dialog opened before that loses focus to it.
 */
let promoting: MemberRow | null = null;
let selectOpen = false;
function flushPromotion(): void {
  const m = promoting;
  if (m === null || selectOpen) return;
  promoting = null;
  setTimeout(() => ask({ kind: "promote", member: m }), 0);
}
function onSelectOpen(isOpen: boolean): void {
  selectOpen = isOpen;
  // A pick recorded by a select that unmounted before closing must not leak into the next one.
  if (isOpen) promoting = null;
  flushPromotion();
}
function onRole(m: MemberRow, v: unknown): void {
  const role = typeof v === "string" ? parseOrgRole(v) : null;
  if (role === null || role === m.role) return;
  // Owners can delete the organization: ask before granting it.
  if (role === "owner") {
    promoting = m;
    flushPromotion();
  } else emit("change-role", m, role);
}

const root = ref<HTMLElement | null>(null);
/** Set when a confirmed action runs: focus returns once the list settles (the select or row may be gone). */
let refocus = false;
function byTestId(id: string): HTMLElement | null {
  const all = root.value?.querySelectorAll<HTMLElement>("[data-testid]");
  return Array.from(all ?? []).find((el) => el.dataset.testid === id) ?? null;
}
/** The control that opened the dialog, else its row, else the table: focus never falls to the page body. */
function focusOpener(): void {
  const pending = action.value;
  if (pending === null) return;
  const email = pending.member.email;
  const ids =
    pending.kind === "promote"
      ? [`role-select-${email}`, `member-actions-${email}`]
      : [`member-actions-${email}`, `role-select-${email}`];
  const target =
    ids.map(byTestId).find((el) => el?.matches(":not(:disabled)")) ??
    byTestId(`member-row-${email}`) ??
    root.value;
  target?.focus();
}
function onCloseFocus(event: Event): void {
  event.preventDefault();
  focusOpener();
}
function settle(): void {
  if (!refocus) return;
  void nextTick(() => {
    // Only when focus was lost or is still in the table: never pull it from where the user went.
    const active = document.activeElement;
    if (
      active === null ||
      active === document.body ||
      root.value?.contains(active)
    )
      focusOpener();
  });
}
watch(
  () => props.busyId,
  (id) => id === null && settle(),
);
watch(
  () => props.members,
  () => {
    settle();
    refocus = false;
  },
);

const TEXT = {
  remove: {
    title: (m: MemberRow, _org?: string) => `Remove ${m.email}?`,
    body: "They lose access to the organization and its projects now. API keys they created keep working.",
    label: "Remove member",
  },
  transfer: {
    title: (m: MemberRow, _org?: string) => `Make ${m.email} the owner?`,
    body: "They become the owner and you become an admin. Only the new owner can undo this.",
    label: "Transfer ownership",
  },
  promote: {
    title: (m: MemberRow, _org?: string) => `Make ${m.email} an owner?`,
    body: `${ROLE_DESCRIPTIONS.owner} They get the same powers as you, including changing or removing other owners, you included.`,
    label: "Make owner",
  },
  leave: {
    title: (_m: MemberRow, org: string | undefined) =>
      org ? `Leave ${org}?` : "Leave this organization?",
    body: "You lose access to the organization and its projects. An owner has to invite you again to come back.",
    label: "Leave organization",
  },
} as const;

function confirm(): void {
  const pending = action.value;
  if (pending === null) return;
  open.value = false;
  refocus = true;
  if (pending.kind === "remove") emit("remove", pending.member);
  else if (pending.kind === "transfer") emit("transfer", pending.member);
  else if (pending.kind === "promote")
    emit("change-role", pending.member, "owner");
  else emit("leave");
}
</script>

<template>
  <div ref="root" tabindex="-1" class="outline-none">
    <Table size="dense" :class="CARD_TABLE" data-testid="member-table">
      <TableHeader :class="CARD_HEAD">
        <TableRow>
          <TableHead>Member</TableHead>
          <TableHead class="w-40">Role</TableHead>
          <TableHead class="w-12"
            ><span class="sr-only">Actions</span></TableHead
          >
        </TableRow>
      </TableHeader>
      <TableBody :class="CARD_BODY">
        <TableRow
          v-for="m in members"
          :key="m.id"
          :class="CARD_ROW"
          tabindex="-1"
          :data-testid="`member-row-${m.email}`"
        >
          <TableCell
            :class="CARD_CELL"
            class="whitespace-normal max-md:col-span-2"
          >
            <div class="flex flex-wrap items-center gap-2">
              <span>{{ m.email }}</span>
              <Badge v-if="isSelf(m)" variant="outline">You</Badge>
              <Badge
                v-if="isLastOwner(m)"
                variant="soft"
                :data-testid="`last-owner-${m.email}`"
                >Last owner</Badge
              >
            </div>
            <p
              v-if="m.role === 'owner' && !canTouch(m) && canManage"
              class="mt-1 max-w-md text-xs text-muted-foreground"
              :data-testid="`owner-only-hint-${m.email}`"
            >
              {{ OWNER_ONLY_HINT }}
            </p>
            <p
              v-else-if="isLastOwner(m) && (canManage || isSelf(m))"
              class="mt-1 max-w-md text-xs text-muted-foreground"
              :data-testid="`last-owner-hint-${m.email}`"
            >
              {{ LAST_OWNER_HINT }}
            </p>
          </TableCell>

          <TableCell :class="CARD_CELL">
            <Select
              v-if="canTouch(m)"
              :model-value="m.role"
              :disabled="isLastOwner(m) || busyId === m.id"
              @update:model-value="(v) => onRole(m, v)"
              @update:open="onSelectOpen"
            >
              <SelectTrigger
                class="w-full"
                :aria-label="`Role of ${m.email}`"
                :data-testid="`role-select-${m.email}`"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent class="max-w-72">
                <SelectItem
                  v-for="r in roleOptions(m)"
                  :key="r"
                  :value="r"
                  :description="ROLE_DESCRIPTIONS[r]"
                  :data-testid="`role-option-${m.email}-${r}`"
                  >{{ r }}</SelectItem
                >
              </SelectContent>
            </Select>
            <Badge v-else variant="soft">{{ m.role }}</Badge>
          </TableCell>

          <TableCell :class="CARD_CELL" class="text-right">
            <DropdownMenu v-if="canTouch(m) || isSelf(m) || canReset(m)">
              <DropdownMenuTrigger as-child>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  :aria-label="`Actions for ${m.email}`"
                  :disabled="busyId === m.id"
                  :data-testid="`member-actions-${m.email}`"
                >
                  <MoreHorizontalIcon />
                </Button>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end" class="w-64">
                <DropdownMenuItem
                  v-if="isOwner && !isSelf(m) && m.role !== 'owner'"
                  :data-testid="`member-transfer-${m.email}`"
                  @select="ask({ kind: 'transfer', member: m })"
                >
                  <KeyRoundIcon />
                  Transfer ownership…
                </DropdownMenuItem>
                <DropdownMenuSeparator
                  v-if="isOwner && !isSelf(m) && m.role !== 'owner'"
                />
                <DropdownMenuItem
                  v-if="canReset(m)"
                  data-testid="member-reset-link"
                  @select="emit('reset-link', m)"
                >
                  <LinkIcon />
                  Create password reset link
                </DropdownMenuItem>
                <DropdownMenuSeparator v-if="canReset(m) && canTouch(m)" />
                <DropdownMenuItem
                  v-if="isSelf(m)"
                  variant="destructive"
                  :disabled="isLastOwner(m)"
                  :data-testid="`member-leave-${m.email}`"
                  @select="ask({ kind: 'leave', member: m })"
                >
                  <LogOutIcon />
                  Leave organization…
                </DropdownMenuItem>
                <DropdownMenuItem
                  v-else-if="canTouch(m)"
                  variant="destructive"
                  :disabled="isLastOwner(m)"
                  :data-testid="`member-remove-${m.email}`"
                  @select="ask({ kind: 'remove', member: m })"
                >
                  <UserMinusIcon />
                  Remove from organization…
                </DropdownMenuItem>
                <p
                  v-if="isLastOwner(m) && (canTouch(m) || isSelf(m))"
                  class="px-2 pt-1 pb-1.5 text-xs text-muted-foreground"
                >
                  Disabled: this is the last owner.
                </p>
              </DropdownMenuContent>
            </DropdownMenu>
          </TableCell>
        </TableRow>
      </TableBody>
    </Table>

    <ConfirmDialog
      v-model:open="open"
      :title="
        action ? TEXT[action.kind].title(action.member, organizationName) : ''
      "
      :confirm-label="action ? TEXT[action.kind].label : 'Confirm'"
      testid="member-confirm"
      @confirm="confirm"
      @close-auto-focus="onCloseFocus"
    >
      <p v-if="action" class="text-muted-foreground">
        {{ TEXT[action.kind].body }}
      </p>
    </ConfirmDialog>
  </div>
</template>
