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
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import Panel from "@/components/views/Panel.vue";
import PanelHeader from "@/components/views/PanelHeader.vue";
import { Label } from "@/components/ui/label";
import type { EnvironmentRow } from "#shared/environment-status";
import type { PendingDeletion as PendingItem } from "#shared/purge";
import { environmentKeysPath, environmentPath } from "@/lib/nav";
import {
  CARD_BODY,
  CARD_CELL,
  CARD_HEAD,
  CARD_ROW,
  CARD_TABLE,
} from "@/lib/table-cards";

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
  <Panel class="min-h-0 flex-1" data-testid="env-section">
    <template #header>
      <PanelHeader title="Environments" :count="environments.length">
        <Button
          v-if="canCreate && !adding"
          variant="outline"
          size="xs"
          data-testid="env-add"
          @click="openAdd"
        >
          <Plus />Add environment
        </Button>
      </PanelHeader>
      <form
        v-if="adding"
        class="flex flex-wrap items-center gap-2 border-b border-border px-3.5 py-2"
        @submit.prevent="submit"
        @keydown.esc="adding = false"
      >
        <Label for="env-name" class="text-sm">New environment</Label>
        <Input
          id="env-name"
          ref="nameInput"
          v-model="name"
          size="sm"
          placeholder="QA"
          class="w-48"
          data-testid="env-name"
          :disabled="creating"
        />
        <Button
          type="submit"
          size="sm"
          data-testid="env-create"
          :disabled="creating || name.trim() === ''"
          >Add</Button
        >
        <Button type="button" variant="ghost" size="sm" @click="adding = false"
          >Cancel</Button
        >
      </form>
    </template>

    <Table size="dense" :class="CARD_TABLE" data-testid="env-list">
      <TableHeader :class="CARD_HEAD">
        <TableRow>
          <TableHead>Environment</TableHead>
          <TableHead>Data</TableHead>
          <TableHead>Keys</TableHead>
          <TableHead><span class="sr-only">Actions</span></TableHead>
        </TableRow>
      </TableHeader>
      <TableBody :class="CARD_BODY">
        <TableRow
          v-for="env in environments"
          :id="`env-live-${env.id}`"
          :key="env.id"
          tabindex="-1"
          :class="CARD_ROW"
          class="outline-none focus-visible:bg-muted/50"
          :data-testid="`env-row-${env.slug}`"
        >
          <TableCell :class="CARD_CELL" class="max-md:col-span-2">
            <span class="font-medium">{{ env.name }}</span>
            <Badge variant="soft" class="ml-2 font-mono">{{ env.slug }}</Badge>
          </TableCell>
          <TableCell :class="CARD_CELL" class="max-md:col-span-2">
            <IngestStatus
              :status="env.status"
              :now="now"
              :keys-to="environmentKeysPath(projectId, env.id)"
              compact
              linkless
            />
          </TableCell>
          <TableCell :class="CARD_CELL">
            <button
              v-if="canReadKeys"
              type="button"
              class="rounded-md py-0.5 text-[13px] text-muted-foreground tabular-nums hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none"
              :aria-label="`${env.status.activeKeys} active ${env.status.activeKeys === 1 ? 'key' : 'keys'} in ${env.name}: show them`"
              :data-testid="`env-keys-${env.slug}`"
              @click="emit('show-keys', env.slug)"
            >
              <KeyRound class="mr-1 inline size-3.5 align-[-2px]" />{{
                env.status.activeKeys
              }}
              {{ env.status.activeKeys === 1 ? "key" : "keys" }}
            </button>
          </TableCell>
          <TableCell :class="CARD_CELL" class="text-right">
            <div class="flex items-center justify-end gap-1">
              <Button
                as-child
                variant="outline"
                size="xs"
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
                    size="icon-xs"
                    :aria-label="`Actions for ${env.name}`"
                    :data-testid="`env-actions-${env.slug}`"
                  >
                    <MoreHorizontal />
                  </Button>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" class="w-48">
                  <DropdownMenuItem as-child>
                    <RouterLink
                      :to="environmentPath(projectId, env.id, 'settings')"
                      ><Settings />Settings</RouterLink
                    >
                  </DropdownMenuItem>
                  <DropdownMenuItem as-child>
                    <RouterLink :to="environmentKeysPath(projectId, env.id)"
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
            </div>
          </TableCell>
        </TableRow>
        <TableRow
          v-for="env in deleted"
          :key="env.id"
          :class="CARD_ROW"
          class="text-muted-foreground"
          :data-testid="`env-pending-${env.id}`"
        >
          <TableCell colspan="4" :class="CARD_CELL" class="max-md:col-span-2">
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
          </TableCell>
        </TableRow>
      </TableBody>
    </Table>
  </Panel>
</template>
