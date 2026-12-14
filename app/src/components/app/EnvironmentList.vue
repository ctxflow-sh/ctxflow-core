<script setup lang="ts">
/**
 * Environments of a project, one compact row each: name and slug, ingest status, active keys (a
 * click opens their tab in the keys section), Open (Health) and a menu with Settings, Keys and Copy
 * id. Environments deleted in the last days stay listed with Cancel deletion and Delete now. The views of an
 * environment are in the sidebar, so the rows do not repeat them.
 */
import { nextTick, ref, useTemplateRef } from "vue";
import { RouterLink } from "vue-router";
import {
  ArrowRight,
  Copy,
  KeyRound,
  MoreHorizontal,
  Plus,
  Settings,
} from "@lucide/vue";
import { toast } from "vue-sonner";
import IngestStatus from "@/components/app/IngestStatus.vue";
import PendingDeletion from "@/components/app/PendingDeletion.vue";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import type { EnvironmentRow } from "#shared/environment-status";
import type { PendingDeletion as PendingItem } from "#shared/purge";
import { environmentPath } from "@/lib/nav";

defineProps<{
  projectId: string;
  environments: readonly EnvironmentRow[];
  deleted: readonly PendingItem[];
  now: number | null;
  canCreate: boolean;
  canManage: boolean;
  canReadKeys: boolean;
  creating: boolean;
  restoring: boolean;
  /** Ids of the pending environments whose purge was started ("Delete now"). */
  purging: ReadonlySet<string>;
}>();
const emit = defineEmits<{
  create: [name: string];
  cancel: [env: PendingItem];
  purge: [env: PendingItem];
  "show-keys": [slug: string];
}>();

const adding = ref(false);
const name = ref("");
const nameInput = useTemplateRef<{ $el: HTMLInputElement }>("nameInput");

async function openAdd(): Promise<void> {
  adding.value = true;
  await nextTick();
  nameInput.value?.$el.focus();
}
function submit(): void {
  if (name.value.trim() === "") return;
  emit("create", name.value.trim());
  name.value = "";
  adding.value = false;
}
async function copyId(id: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(id);
    toast.success("Environment id copied.");
  } catch {
    toast.error("Could not copy. Select the id and copy it by hand.");
  }
}
</script>

<template>
  <section
    class="flex flex-col gap-3"
    aria-labelledby="environments-title"
    data-testid="env-section"
  >
    <div class="flex items-center gap-3">
      <h2
        id="environments-title"
        class="text-lg font-semibold tracking-[-0.01em]"
      >
        Environments
      </h2>
      <Button
        v-if="canCreate && !adding"
        variant="outline"
        size="sm"
        class="ml-auto"
        data-testid="env-add"
        @click="openAdd"
      >
        <Plus />Add environment
      </Button>
    </div>

    <form
      v-if="adding"
      class="flex items-end gap-2 rounded-xl border border-border bg-card p-3"
      @submit.prevent="submit"
      @keydown.esc="adding = false"
    >
      <div class="flex flex-1 flex-col gap-1.5">
        <Label for="env-name">Name of the new environment</Label>
        <Input
          id="env-name"
          ref="nameInput"
          v-model="name"
          placeholder="QA"
          data-testid="env-name"
          :disabled="creating"
        />
      </div>
      <Button
        type="submit"
        data-testid="env-create"
        :disabled="creating || name.trim() === ''"
        >Add</Button
      >
      <Button type="button" variant="ghost" @click="adding = false"
        >Cancel</Button
      >
    </form>

    <ul
      class="divide-y divide-border rounded-xl border border-border bg-card"
      data-testid="env-list"
    >
      <li
        v-for="env in environments"
        :id="`env-live-${env.id}`"
        :key="env.id"
        tabindex="-1"
        class="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 outline-none focus-visible:bg-muted/50"
        :data-testid="`env-row-${env.slug}`"
      >
        <div class="flex min-w-0 flex-1 basis-full flex-col gap-1 sm:basis-0">
          <div class="flex items-center gap-2">
            <span class="truncate font-medium">{{ env.name }}</span>
            <Badge variant="soft" class="font-mono">{{ env.slug }}</Badge>
          </div>
          <IngestStatus
            :status="env.status"
            :now="now"
            :keys-to="environmentPath(projectId, env.id, 'keys')"
            compact
            linkless
          />
        </div>
        <button
          v-if="canReadKeys"
          type="button"
          class="rounded-md px-2 py-1 text-[13px] text-muted-foreground tabular-nums hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
          :aria-label="`${env.status.activeKeys} active ${env.status.activeKeys === 1 ? 'key' : 'keys'} in ${env.name}: show them`"
          :data-testid="`env-keys-${env.slug}`"
          @click="emit('show-keys', env.slug)"
        >
          <KeyRound class="mr-1 inline size-3.5 align-[-2px]" />{{
            env.status.activeKeys
          }}
          {{ env.status.activeKeys === 1 ? "key" : "keys" }}
        </button>
        <Button
          as-child
          variant="outline"
          size="sm"
          :data-testid="`env-open-${env.slug}`"
        >
          <RouterLink :to="environmentPath(projectId, env.id)"
            >Open<ArrowRight
          /></RouterLink>
        </Button>
        <DropdownMenu>
          <DropdownMenuTrigger as-child>
            <Button
              variant="ghost"
              size="icon"
              class="size-8"
              :aria-label="`Actions for ${env.name}`"
              :data-testid="`env-actions-${env.slug}`"
            >
              <MoreHorizontal />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" class="w-48">
            <DropdownMenuItem as-child>
              <RouterLink :to="environmentPath(projectId, env.id, 'settings')"
                ><Settings />Settings</RouterLink
              >
            </DropdownMenuItem>
            <DropdownMenuItem as-child>
              <RouterLink :to="environmentPath(projectId, env.id, 'keys')"
                ><KeyRound />Keys and rotation</RouterLink
              >
            </DropdownMenuItem>
            <DropdownMenuItem
              :data-testid="`env-id-${env.slug}`"
              @select="copyId(env.id)"
            >
              <Copy />Copy environment id
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </li>
      <li
        v-for="env in deleted"
        :key="env.id"
        class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 px-4 py-3 text-muted-foreground"
        :data-testid="`env-pending-${env.id}`"
      >
        <PendingDeletion
          :name="env.name"
          :purge-after="env.purgeAfter"
          :testid="`env-cancel-deletion-${env.id}`"
          lost="its data and API keys"
          :can-cancel="canManage"
          :can-purge="canManage"
          :purging="env.purging || purging.has(env.id)"
          :busy="restoring"
          @cancel="emit('cancel', env)"
          @purge="emit('purge', env)"
        />
      </li>
    </ul>
  </section>
</template>
