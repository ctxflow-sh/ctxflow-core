<script setup lang="ts">
/** Organization settings page: rename, members link and the danger zone. Presentational. */
import { ArrowRightIcon, UsersIcon } from "@lucide/vue";
import DangerZone from "@/components/app/DangerZone.vue";
import type { DeleteImpact } from "@/lib/account-data";
import { plural } from "@/lib/format";

defineProps<{
  name: string;
  memberCount: number;
  /** Null until the impact has loaded. */
  impact: DeleteImpact | null;
  now: number;
  /** Owner or admin: may rename. */
  canManage: boolean;
  /** Owner only: may delete. */
  canDelete: boolean;
  renaming?: boolean;
  deleting?: boolean;
}>();
defineEmits<{ rename: [name: string]; delete: [] }>();
/** Open state of the delete confirmation, so the page can load the impact when it opens. */
const confirmOpen = defineModel<boolean>("open", { default: false });
</script>

<template>
  <section
    class="mx-auto flex max-w-3xl flex-col gap-6"
    data-testid="org-settings"
  >
    <div>
      <h1 class="text-2xl font-semibold tracking-[-0.02em]">Organization</h1>
      <p class="text-sm text-muted-foreground">
        Name, team and deletion of this organization.
      </p>
    </div>

    <NuxtLink
      to="/members"
      class="group flex items-center gap-3 rounded-xl border border-border bg-card px-4 py-3.5 transition-colors hover:bg-accent"
      data-testid="org-members-link"
    >
      <UsersIcon class="size-4 text-muted-foreground" aria-hidden="true" />
      <div class="flex flex-col">
        <span class="text-sm font-medium">Members</span>
        <span class="text-sm text-muted-foreground"
          >{{ plural(memberCount, "member") }} · roles, invitations</span
        >
      </div>
      <ArrowRightIcon
        class="ml-auto size-4 text-muted-foreground transition-transform group-hover:translate-x-0.5"
        aria-hidden="true"
      />
    </NuxtLink>

    <DangerZone
      v-model:open="confirmOpen"
      scope="organization"
      :name="name"
      :impact="impact"
      :now="now"
      :can-manage="canManage"
      :can-delete="canDelete"
      :renaming="renaming"
      :deleting="deleting"
      @rename="(n) => $emit('rename', n)"
      @delete="$emit('delete')"
    />
  </section>
</template>
