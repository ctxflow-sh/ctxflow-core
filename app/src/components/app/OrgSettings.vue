<script setup lang="ts">
/** Organization settings page: rename, members link and the danger zone. Presentational. */
import { ArrowRightIcon, UsersIcon } from "@lucide/vue";
import { RouterLink } from "vue-router";
import DangerZone from "@/components/app/DangerZone.vue";
import RenameForm from "@/components/app/RenameForm.vue";
import type { DeleteImpact } from "@/lib/account-data";
import { plural } from "@/lib/format";
import ViewHeader from "@/components/views/ViewHeader.vue";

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
      <ViewHeader title="Organization" />
      <p class="text-sm text-muted-foreground">
        <template v-if="canManage"
          >Name, team and deletion of this organization.</template
        ><template v-else
          ><strong class="font-medium text-foreground" data-testid="org-name">{{
            name
          }}</strong
          >. Only an owner or admin can change its settings.</template
        >
      </p>
    </div>

    <RouterLink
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
    </RouterLink>

    <RenameForm
      v-if="canManage"
      scope="organization"
      :name="name"
      :renaming="renaming"
      @rename="(n) => $emit('rename', n)"
    />

    <DangerZone
      v-model:open="confirmOpen"
      scope="organization"
      :name="name"
      :impact="impact"
      :now="now"
      :can-manage="canManage"
      :can-delete="canDelete"
      :deleting="deleting"
      @delete="$emit('delete')"
    />
  </section>
</template>
